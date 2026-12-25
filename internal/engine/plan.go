package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/picklr-io/picklr/internal/ir"
	"github.com/picklr-io/picklr/internal/logging"
	"github.com/picklr-io/picklr/internal/provider"
	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

// Engine orchestrates the lifecycle of resources.
type Engine struct {
	registry        *provider.Registry
	ContinueOnError bool // If true, apply continues past failures instead of stopping
	// Replace lists addresses to replace even though their configuration
	// hasn't changed (--replace), like tainting them without writing state.
	Replace []string
	// Parallelism caps concurrent resource operations during apply; 0 means
	// the default (10).
	Parallelism int
	// Checkpoint, when set, is called with a copy of the state after each
	// change an apply completes, so it can be saved before the run ends.
	// Calls are made one at a time, newest state last; an error is logged
	// and the apply goes on.
	Checkpoint func(*ir.State) error
	// RemoteState reads other configurations' state for
	// picklr_remote_state data sources.
	RemoteState RemoteStateReader
}

func NewEngine(registry *provider.Registry) *Engine {
	return &Engine{
		registry: registry,
	}
}

// CreatePlan generates an execution plan by comparing desired config with current state.
func (e *Engine) CreatePlan(ctx context.Context, cfg *ir.Config, state *ir.State) (*ir.Plan, error) {
	return e.CreatePlanWithTargets(ctx, cfg, state, nil)
}

// CreatePlanWithTargets generates a plan filtered to specific resource addresses.
// If targets is nil or empty, all resources are planned.
func (e *Engine) CreatePlanWithTargets(ctx context.Context, cfg *ir.Config, state *ir.State, targets []string) (*ir.Plan, error) {
	logging.Debug("creating plan", "resources", len(cfg.Resources), "state_resources", len(state.Resources), "targets", len(targets))
	plan := &ir.Plan{
		Metadata: &ir.PlanMetadata{
			Timestamp:    time.Now().UTC().Format(time.RFC3339),
			StateLineage: state.Lineage,
			StateSerial:  &state.Serial,
		},
		Changes: []*ir.ResourceChange{},
		Summary: &ir.PlanSummary{},
		Outputs: cfg.Outputs,

		SensitiveOutputs: cfg.SensitiveOutputs,
	}
	if err := validateChecks(cfg.Checks); err != nil {
		return nil, err
	}
	for _, name := range cfg.SensitiveOutputs {
		if _, ok := cfg.Outputs[name]; !ok {
			return nil, fmt.Errorf("sensitiveOutputs names %q, which isn't an output", name)
		}
	}

	// 1. Load all required providers
	for _, res := range append(append([]*ir.Resource(nil), cfg.Resources...), cfg.Data...) {
		if err := e.registry.LoadProvider(res.Provider); err != nil {
			return nil, fmt.Errorf("failed to load provider %s: %w", res.Provider, err)
		}
	}

	providerConfigs := ProviderSettings(cfg, state)
	if err := e.registry.Configure(ctx, providerConfigs); err != nil {
		return nil, err
	}
	plan.Providers = providerConfigs

	// 1.5 Expand for_each/count resources
	cfg.Resources = ExpandForEach(cfg.Resources)

	if err := validateResources(append(append([]*ir.Resource(nil), cfg.Resources...), cfg.Data...)); err != nil {
		return nil, err
	}
	if err := validateProviderAliases(append(append([]*ir.Resource(nil), cfg.Resources...), cfg.Data...), cfg.Providers); err != nil {
		return nil, err
	}

	// 2. Build dependency graph for ordering. Data sources are in it too,
	// so each is read before the resources that reference it.
	dag, err := BuildDAG(append(append([]*ir.Resource(nil), cfg.Resources...), cfg.Data...))
	if err != nil {
		return nil, fmt.Errorf("failed to build dependency graph: %w", err)
	}
	// Record resolved dependency addresses so they are persisted in state and
	// can order a later destroy.
	for _, res := range cfg.Resources {
		deps := append([]string(nil), dag.Dependencies(resourceAddr(res))...)
		sort.Strings(deps)
		res.DependsOn = deps
	}

	// Resources to replace must be in the configuration. Each value is an
	// address, a type or a glob pattern (ir.MatchAddress).
	forceReplace := make(map[string]bool)
	for _, p := range e.Replace {
		matched := false
		for _, res := range cfg.Resources {
			if ir.MatchAddress(p, res.Type, res.Name) {
				forceReplace[resourceAddr(res)] = true
				matched = true
			}
		}
		if !matched {
			return nil, fmt.Errorf("--replace %s: no such resource in the configuration", p)
		}
	}

	// 2.5 Apply moved entries to state, so moved resources plan under their
	// new addresses.
	for _, m := range cfg.Moved {
		if _, ok := dag.nodes[m.To]; !ok {
			return nil, fmt.Errorf("moved %s to %s, which isn't in the configuration", m.From, m.To)
		}
		found, err := MoveResource(state, m.From, m.To)
		if err != nil {
			return nil, fmt.Errorf("moved: %w", err)
		}
		if found {
			plan.Moves = append(plan.Moves, m)
		}
	}

	// 2.6 Removed entries drop resources from state without destroying them.
	for _, addr := range cfg.Removed {
		if _, ok := dag.nodes[addr]; ok {
			return nil, fmt.Errorf("removed %s, which is still in the configuration", addr)
		}
		if ForgetResource(state, addr) {
			plan.Forget = append(plan.Forget, addr)
		}
	}

	// 2.7 Imports entries: look up resources not yet in state and plan
	// against what was found, as apply will import them first.
	for _, imp := range cfg.Imports {
		if _, ok := dag.nodes[imp.To]; !ok {
			return nil, fmt.Errorf("import %s, which isn't in the configuration", imp.To)
		}
		if stateHas(state, imp.To) {
			continue
		}
		var res *ir.Resource
		for _, r := range cfg.Resources {
			if resourceAddr(r) == imp.To {
				res = r
			}
		}
		imported, err := e.ImportResource(ctx, res, imp.ID)
		if err != nil {
			return nil, fmt.Errorf("import %s: %w", imp.To, err)
		}
		state.Resources = append(state.Resources, imported)
		plan.Imports = append(plan.Imports, &ir.PlannedImport{ID: imp.ID, Resource: res})
	}

	// 3. Build state map for quick lookup
	stateMap := make(map[string]*ir.ResourceState)
	for _, res := range state.Resources {
		addr := fmt.Sprintf("%s.%s", res.Type, res.Name)
		stateMap[addr] = res
	}

	// 4. Build config map for quick lookup
	configByAddr := make(map[string]*ir.Resource)
	for _, res := range cfg.Resources {
		addr := resourceAddr(res)
		configByAddr[addr] = res
	}

	// 5. Build target set (if targets specified, include their dependencies)
	targets, err = expandTargets(targets, cfg.Resources, state)
	if err != nil {
		return nil, err
	}
	var targetSet map[string]bool
	if len(targets) > 0 {
		targetSet = make(map[string]bool)
		for _, t := range targets {
			targetSet[t] = true
		}
		// Add transitive dependencies of targets
		for _, t := range targets {
			for _, dep := range dag.TransitiveDeps(t) {
				targetSet[dep] = true
			}
		}
	}

	// 6. Iterate desired resources in dependency order. Resources being
	// created or replaced get new values, so references to them are known
	// only after apply and their dependents are planned again.
	pending := make(map[string]bool)
	changed := make(map[string]bool) // created, updated or replaced
	dataByAddr := make(map[string]*ir.Resource)
	for _, d := range cfg.Data {
		dataByAddr[resourceAddr(d)] = d
	}
	dataRead := make(map[string]*ir.ResourceState)
	for _, addr := range dag.CreationOrder() {
		if d, ok := dataByAddr[addr]; ok {
			var read *ir.DataRead
			// A data source that depends on a resource with changes reads
			// what that change leaves behind, so it is read during apply.
			deferred := false
			for _, dep := range dag.dependsOn[addr] {
				if changed[dep] {
					deferred = true
				}
			}
			if !deferred {
				read, err = e.readData(ctx, d, state, dataRead, pending)
				if err != nil {
					return nil, err
				}
			}
			if read == nil {
				// Read during apply; what it finds is known after apply.
				pending[addr] = true
				changed[addr] = true
				plan.Changes = append(plan.Changes, &ir.ResourceChange{Address: addr, Action: "READ", Desired: d})
				plan.Summary.Read++
				continue
			}
			plan.Data = append(plan.Data, read)
			dataRead[addr] = DataState(read)
			continue
		}
		res, ok := configByAddr[addr]
		if !ok {
			continue
		}
		res, err = withDataValues(res, dataRead)
		if err != nil {
			return nil, err
		}

		// Skip non-targeted resources
		if targetSet != nil && !targetSet[addr] {
			plan.Summary.NoOp++
			continue
		}

		resourceType := res.Type
		if resourceType == "" {
			resourceType = "null_resource"
		}

		prov, err := e.registry.Get(res.Provider)
		if err != nil {
			return nil, err
		}

		prior, hasPrior := stateMap[addr]
		if hasPrior {
			res = withIgnoredChanges(res, prior)
		}

		// A tainted resource, one named by --replace, or one whose
		// replaceTriggeredBy resources change is always replaced, whatever
		// the provider says.
		var triggeredBy []string
		for _, t := range dag.triggers[addr] {
			if changed[t] {
				triggeredBy = append(triggeredBy, t)
			}
		}
		// A resource moving to another provider configuration (e.g. another
		// region) can't be updated through the new one: the old resource is
		// destroyed through the configuration state recorded.
		movedProvider := hasPrior && providerMoved(prior, res)
		if hasPrior && (isTainted(prior) || forceReplace[addr] || len(triggeredBy) > 0 || movedProvider) {
			changed[addr] = true
			pending[addr] = true
			if err := enforceLifecycle(res, pb.PlanResponse_REPLACE, addr); err != nil {
				return nil, err
			}
			plan.Changes = append(plan.Changes, &ir.ResourceChange{
				Address: addr,
				Action:  pb.PlanResponse_REPLACE.String(),
				Desired: res,
				Prior: &ir.Resource{
					Type:       prior.Type,
					Name:       prior.Name,
					Provider:   prior.Provider,
					Properties: prior.Inputs,
				},
				Diff:        buildPropertyDiff(prior.Inputs, res.Properties),
				TriggeredBy: triggeredBy,
			})
			plan.Summary.Replace++
			continue
		}

		// References to resources being created or replaced resolve to new
		// values: the provider plans them as changed.
		plannedProps := res.Properties
		var knownAfter []string
		if hasPrior {
			plannedProps, knownAfter = pendingAttributes(res.Properties, pending)
		}

		// Inputs identical to what was last applied: nothing to do. Drift in the
		// real infrastructure is picked up by `picklr refresh` / `plan --refresh`.
		if hasPrior && len(knownAfter) == 0 && valuesEqual(prior.Inputs, res.Properties) &&
			!provider.AlwaysPlans(prov, resourceType) {
			plan.Summary.NoOp++
			continue
		}

		// Prepare request
		props := normalizeValue(plannedProps)
		desiredJSON, err := json.Marshal(props)
		if err != nil {
			return nil, fmt.Errorf("failed to marshal properties for %s: %w", res.Name, err)
		}

		var priorJSON, priorInputsJSON []byte
		if hasPrior {
			priorJSON, _ = json.Marshal(normalizeValue(prior.Outputs))
			priorInputsJSON, _ = json.Marshal(normalizeValue(prior.Inputs))
		}

		resp, err := prov.Plan(ctx, &pb.PlanRequest{
			Type:              resourceType,
			Name:              res.Name,
			DesiredConfigJson: desiredJSON,
			PriorStateJson:    priorJSON,
			PriorInputsJson:   priorInputsJSON,
		})
		if err != nil {
			return nil, fmt.Errorf("plan failed for %s: %w", addr, err)
		}

		if resp.Action != pb.PlanResponse_NOOP {
			// Enforce lifecycle rules
			if err := enforceLifecycle(res, resp.Action, addr); err != nil {
				return nil, err
			}

			action := resp.Action
			change := &ir.ResourceChange{
				Address: addr,
				Action:  action.String(),
				Desired: res,
			}

			if hasPrior {
				change.Prior = &ir.Resource{
					Type:       prior.Type,
					Name:       prior.Name,
					Provider:   prior.Provider,
					Properties: prior.Inputs,
				}
				change.Diff = buildPropertyDiff(prior.Inputs, res.Properties)
				if len(knownAfter) > 0 {
					change.Diff = markDiffKnownAfterApply(change.Diff, prior.Inputs, plannedProps, knownAfter)
				}
				if action == pb.PlanResponse_REPLACE {
					for _, attr := range resp.RequiresReplace {
						if d, ok := change.Diff[attr]; ok {
							d.ForcesReplacement = true
						} else if v, ok := res.Properties[attr]; ok {
							// Configured the same, but what it names changed
							// (a docker_image's build context files).
							change.Diff[attr] = &ir.PropertyDiff{Before: v, After: v, Action: "noop", ForcesReplacement: true}
						}
					}
				}
				if action == pb.PlanResponse_UPDATE {
					for _, attr := range resp.ChangedAttributes {
						if _, ok := change.Diff[attr]; ok {
							continue
						}
						if v, ok := res.Properties[attr]; ok {
							// Configured the same, but what it names changed
							// (a local_file's source file).
							change.Diff[attr] = &ir.PropertyDiff{Before: v, After: v, Action: "noop"}
						}
					}
				}
			} else {
				change.Diff = buildCreateDiff(res.Properties)
			}

			plan.Changes = append(plan.Changes, change)
			changed[addr] = true
			if action == pb.PlanResponse_CREATE || action == pb.PlanResponse_REPLACE {
				pending[addr] = true
			}

			switch action {
			case pb.PlanResponse_CREATE:
				plan.Summary.Create++
			case pb.PlanResponse_UPDATE:
				plan.Summary.Update++
			case pb.PlanResponse_REPLACE:
				plan.Summary.Replace++
			case pb.PlanResponse_DELETE:
				plan.Summary.Delete++
			}
		} else {
			plan.Summary.NoOp++
		}
	}

	// 7. Handle Deletions (resources in state but not in config)
	configMap := make(map[string]bool)
	for _, res := range cfg.Resources {
		addr := resourceAddr(res)
		configMap[addr] = true
	}

	deleteSet := targetSet
	if targetSet != nil {
		deleteSet = withStateDependents(targetSet, state, configMap)
	}
	for _, res := range state.Resources {
		addr := fmt.Sprintf("%s.%s", res.Type, res.Name)
		if !configMap[addr] {
			// Skip non-targeted resources for deletion too. Deleting a
			// target takes the resources that depend on it with it.
			if deleteSet != nil && !deleteSet[addr] {
				continue
			}
			change := &ir.ResourceChange{
				Address: addr,
				Action:  "DELETE",
				Prior: &ir.Resource{
					Type:       res.Type,
					Name:       res.Name,
					Provider:   res.Provider,
					Properties: res.Inputs,
				},
				Diff: buildDeleteDiff(res.Inputs),
			}
			plan.Changes = append(plan.Changes, change)
			plan.Summary.Delete++
		}
	}

	if len(dataRead) > 0 && cfg.Outputs != nil {
		for _, name := range sensitiveDataKeys(normalizeValue(cfg.Outputs), dataRead) {
			if !slices.Contains(cfg.SensitiveOutputs, name) {
				cfg.SensitiveOutputs = append(cfg.SensitiveOutputs, name)
			}
		}
		plan.SensitiveOutputs = cfg.SensitiveOutputs
		outputs, err := substituteData(normalizeValue(cfg.Outputs), dataRead)
		if err != nil {
			return nil, fmt.Errorf("outputs: %w", err)
		}
		cfg.Outputs, _ = outputs.(map[string]any)
		plan.Outputs = cfg.Outputs
	}
	if err := checkProtectedDeletes(plan, stateMap); err != nil {
		return nil, err
	}
	plan.Protect = planProtection(cfg.Resources, stateMap, targetSet)
	if err := checkPlanReferences(plan, cfg, stateMap, dataRead, targetSet != nil); err != nil {
		return nil, err
	}
	if targetSet == nil {
		plan.OutputChanges = planOutputChanges(plan, cfg, state)
	}
	if len(cfg.Checks) > 0 {
		plan.Checks = cfg.Checks
		if len(dataRead) > 0 {
			plan.Checks = make([]*ir.Check, len(cfg.Checks))
			for i, c := range cfg.Checks {
				v, err := substituteData(normalizeValue(c.Value), dataRead)
				if err != nil {
					return nil, fmt.Errorf("check %s: %w", c.Name, err)
				}
				cp := *c
				cp.Value = v
				plan.Checks[i] = &cp
			}
		}
		plan.CheckResults = EvaluateChecks(plan.Checks, state, planPending(plan))
	}
	markSensitive(plan, state)
	return plan, nil
}

// enforceLifecycle checks lifecycle rules and returns an error if violated.
func enforceLifecycle(res *ir.Resource, action pb.PlanResponse_Action, addr string) error {
	if res.Lifecycle == nil {
		return nil
	}

	if res.Lifecycle.PreventDestroy && (action == pb.PlanResponse_DELETE || action == pb.PlanResponse_REPLACE) {
		return fmt.Errorf("resource %s has prevent_destroy set but plan requires destruction", addr)
	}

	return nil
}

// buildPropertyDiff compares prior and desired properties and returns a diff map.
func buildPropertyDiff(prior, desired map[string]any) map[string]*ir.PropertyDiff {
	diff := make(map[string]*ir.PropertyDiff)

	allKeys := make(map[string]bool)
	for k := range prior {
		allKeys[k] = true
	}
	for k := range desired {
		allKeys[k] = true
	}

	for k := range allKeys {
		priorVal, inPrior := prior[k]
		desiredVal, inDesired := desired[k]

		if !inPrior {
			diff[k] = &ir.PropertyDiff{
				After:  desiredVal,
				Action: "create",
			}
		} else if !inDesired {
			diff[k] = &ir.PropertyDiff{
				Before: priorVal,
				Action: "delete",
			}
		} else if !jsonEqual(priorVal, desiredVal) {
			diff[k] = &ir.PropertyDiff{
				Before: priorVal,
				After:  desiredVal,
				Action: "update",
			}
		}
	}

	return diff
}

func buildCreateDiff(props map[string]any) map[string]*ir.PropertyDiff {
	diff := make(map[string]*ir.PropertyDiff)
	for k, v := range props {
		diff[k] = &ir.PropertyDiff{
			After:  v,
			Action: "create",
		}
	}
	return diff
}

func buildDeleteDiff(props map[string]any) map[string]*ir.PropertyDiff {
	diff := make(map[string]*ir.PropertyDiff)
	for k, v := range props {
		diff[k] = &ir.PropertyDiff{
			Before: v,
			Action: "delete",
		}
	}
	return diff
}

func normalizeValue(v any) any {
	switch val := v.(type) {
	case map[any]any:
		newMap := make(map[string]any)
		for k, v := range val {
			newMap[fmt.Sprintf("%v", k)] = normalizeValue(v)
		}
		return newMap
	case map[string]any:
		newMap := make(map[string]any)
		for k, v := range val {
			newMap[k] = normalizeValue(v)
		}
		return newMap
	case []any:
		newSlice := make([]any, len(val))
		for i, v := range val {
			newSlice[i] = normalizeValue(v)
		}
		return newSlice
	default:
		return val
	}
}

// validateResources rejects configurations the engine cannot address unambiguously.
func validateResources(resources []*ir.Resource) error {
	seen := make(map[string]bool, len(resources))
	for _, res := range resources {
		if res.Name == "" {
			t := res.Type
			if t == "" {
				t = "resource"
			}
			return fmt.Errorf("a %s has no name; every resource needs a unique name", t)
		}
		if err := validatePostconditions(res); err != nil {
			return err
		}
		addr := resourceAddr(res)
		if seen[addr] {
			return fmt.Errorf("duplicate resource address %s; resource names must be unique per type", addr)
		}
		seen[addr] = true
	}
	return nil
}

// isTainted reports whether `picklr taint` marked the resource for recreation.
func isTainted(res *ir.ResourceState) bool {
	if res == nil || res.Outputs == nil {
		return false
	}
	t, ok := res.Outputs["_tainted"].(bool)
	return ok && t
}

// valuesEqual compares two property trees after normalizing PKL map types,
// using their JSON encoding so that numeric types and key order don't matter.
func valuesEqual(a, b map[string]any) bool {
	aj, err1 := json.Marshal(normalizeValue(nilIfEmpty(a)))
	bj, err2 := json.Marshal(normalizeValue(nilIfEmpty(b)))
	if err1 != nil || err2 != nil {
		return false
	}
	return string(aj) == string(bj)
}

func nilIfEmpty(m map[string]any) any {
	if len(m) == 0 {
		return nil
	}
	return m
}

func jsonEqual(a, b any) bool {
	aj, err1 := json.Marshal(normalizeValue(a))
	bj, err2 := json.Marshal(normalizeValue(b))
	return err1 == nil && err2 == nil && string(aj) == string(bj)
}

// CheckPlanFresh returns an error if a saved plan was made against a different
// state than the current one (another apply ran in between, or a different
// workspace). Plans saved before this check existed carry no serial and pass.
func CheckPlanFresh(plan *ir.Plan, state *ir.State) error {
	if plan.Metadata == nil || plan.Metadata.StateSerial == nil {
		return nil
	}
	if plan.Metadata.StateLineage != "" && state.Lineage != "" && plan.Metadata.StateLineage != state.Lineage {
		return fmt.Errorf("saved plan is for a different state (lineage %s, current %s); run 'picklr plan' again",
			plan.Metadata.StateLineage, state.Lineage)
	}
	if *plan.Metadata.StateSerial != state.Serial {
		return fmt.Errorf("saved plan is stale: it was made at state serial %d but the state is now at serial %d; run 'picklr plan' again",
			*plan.Metadata.StateSerial, state.Serial)
	}
	return nil
}

// ProviderSettings returns the settings to configure providers with: those
// in the configuration win over those recorded in state.
func ProviderSettings(cfg *ir.Config, state *ir.State) map[string]any {
	settings := make(map[string]any)
	if state != nil {
		for k, v := range state.Providers {
			settings[k] = v
		}
	}
	if cfg != nil {
		for k, v := range cfg.Providers {
			settings[k] = v
		}
	}
	return settings
}

// withStateDependents returns targets plus every resource in state, not in
// the configuration, that depends on a target being deleted, transitively:
// deleting a resource deletes what depends on it, as a full destroy would.
func withStateDependents(targets map[string]bool, state *ir.State, inConfig map[string]bool) map[string]bool {
	out := make(map[string]bool, len(targets))
	for t := range targets {
		out[t] = true
	}
	for grew := true; grew; {
		grew = false
		for _, r := range state.Resources {
			addr := r.Address()
			if out[addr] || inConfig[addr] {
				continue
			}
			for _, dep := range r.Dependencies {
				if out[dep] && !inConfig[dep] {
					out[addr] = true
					grew = true
					break
				}
			}
		}
	}
	return out
}

// ValidateConfig checks what CreatePlan checks before planning, without
// state or providers: every resource and data source has a unique address,
// and dependencies resolve with no cycle.
func ValidateConfig(cfg *ir.Config) error {
	all := append(append([]*ir.Resource(nil), ExpandForEach(cfg.Resources)...), cfg.Data...)
	if err := validateResources(all); err != nil {
		return err
	}
	if _, err := BuildDAG(all); err != nil {
		return fmt.Errorf("failed to build dependency graph: %w", err)
	}
	if err := validateChecks(cfg.Checks); err != nil {
		return err
	}
	if err := validateProviderAliases(all, cfg.Providers); err != nil {
		return err
	}
	return validateRequiredProviders(cfg.RequiredProviders)
}

// validateProviderAliases requires settings for every provider
// configuration a resource or data source names with providerAlias.
func validateProviderAliases(all []*ir.Resource, providers map[string]any) error {
	for _, r := range all {
		if !strings.Contains(r.Provider, ".") {
			continue
		}
		if _, ok := providers[r.Provider]; !ok {
			base, alias, _ := strings.Cut(r.Provider, ".")
			hint := fmt.Sprintf("providers { [%q] { ... } }", r.Provider)
			if base == "aws" || base == "docker" {
				hint = fmt.Sprintf("%s { providerAliases { [%q] { ... } } }", base, alias)
			}
			return fmt.Errorf("%s.%s: provider configuration %q has no settings: add %s", r.Type, r.Name, r.Provider, hint)
		}
	}
	return nil
}

// validateRequiredProviders rejects requiredProviders entries for
// compiled-in providers, which have no plugin to install.
func validateRequiredProviders(required map[string]*ir.RequiredProvider) error {
	for _, name := range slices.Sorted(maps.Keys(required)) {
		if slices.Contains(provider.Builtin(), name) {
			return fmt.Errorf("requiredProviders: %s is compiled into Picklr and needs no plugin", name)
		}
	}
	return nil
}

// providerMoved reports whether a resource's provider configuration differs
// from the one state recorded. State without a provider (written before
// Picklr recorded one) counts as unchanged.
func providerMoved(prior *ir.ResourceState, res *ir.Resource) bool {
	return prior.Provider != "" && res.Provider != "" && prior.Provider != res.Provider
}
