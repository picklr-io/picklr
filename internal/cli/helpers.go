package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/picklr-io/picklr/internal/engine"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/picklr-io/picklr/internal/ir"
	"github.com/picklr-io/picklr/internal/provider"
	"github.com/picklr-io/picklr/internal/state"
	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

// loadRequiredProviders auto-loads all providers referenced by config resources.
func loadRequiredProviders(registry *provider.Registry, cfg *ir.Config) error {
	seen := make(map[string]bool)
	for _, res := range append(append([]*ir.Resource(nil), cfg.Resources...), cfg.Data...) {
		if res.Provider != "" && !seen[res.Provider] {
			seen[res.Provider] = true
			if err := registry.LoadProvider(res.Provider); err != nil {
				return fmt.Errorf("failed to load provider %s: %w", res.Provider, err)
			}
		}
	}
	return nil
}

// loadStateProviders auto-loads all providers referenced by state resources (needed for DELETE).
func loadStateProviders(registry *provider.Registry, state *ir.State) error {
	seen := make(map[string]bool)
	for _, res := range append(append([]*ir.ResourceState(nil), state.Resources...), state.Data...) {
		if res.Provider != "" && !seen[res.Provider] {
			seen[res.Provider] = true
			if err := registry.LoadProvider(res.Provider); err != nil {
				return fmt.Errorf("failed to load provider %s: %w", res.Provider, err)
			}
		}
	}
	return nil
}

// renderPlanChanges prints the detailed change list for a plan.
func renderPlanChanges(plan *ir.Plan) {
	plan = maskedPlan(plan)
	reset := colorize("\033[0m")
	for _, m := range plan.Moves {
		fmt.Printf("\n  # %s has moved to %s\n", m.From, m.To)
	}
	for _, addr := range plan.Forget {
		fmt.Printf("\n  # %s will be removed from state (it is not destroyed)\n", addr)
	}
	for _, imp := range plan.Imports {
		fmt.Printf("\n  # %s will be imported (id: %s)\n", imp.Address(), imp.ID)
	}
	for _, p := range plan.Protect {
		if p.PreventDestroy {
			fmt.Printf("\n  # %s will be protected from destroy (preventDestroy)\n", p.Address)
		} else {
			fmt.Printf("\n  # %s will no longer be protected from destroy\n", p.Address)
		}
	}
	for _, change := range plan.Changes {
		symbol := "~"
		color := colorize("\033[33m")
		switch change.Action {
		case "CREATE":
			symbol, color = "+", colorize("\033[32m")
		case "DELETE":
			symbol, color = "-", colorize("\033[31m")
		case "REPLACE":
			symbol = "-/+"
		case "READ":
			symbol, color = "<=", colorize("\033[36m")
		case "NOOP":
			symbol, color = " ", ""
		}

		var resourceType, resourceName string
		if change.Desired != nil {
			resourceType = change.Desired.Type
			resourceName = change.Desired.Name
		} else if change.Prior != nil {
			resourceType = change.Prior.Type
			resourceName = change.Prior.Name
		}

		because := ""
		if len(change.TriggeredBy) > 0 {
			because = fmt.Sprintf(", because %s changes (replaceTriggeredBy)", strings.Join(change.TriggeredBy, ", "))
		} else if from, to, ok := providerChange(change); ok {
			because = fmt.Sprintf(", because its provider configuration changes (%s -> %s)", from, to)
		}
		fmt.Printf("\n%s  # %s will be %s%s%s\n", color, change.Address, actionVerb(change.Action), because, reset)
		kind := "resource"
		if change.Action == "READ" {
			kind = "data"
		}
		fmt.Printf("%s  %s %s %q %q {%s\n", color, symbol, kind, resourceType, resourceName, reset)

		for _, l := range changeDiffLines(change) {
			printDiffLine(l.op, l.key, l.value)
		}
		fmt.Printf("%s    }%s\n", color, reset)
	}
	renderOutputChanges(plan.OutputChanges)
}

// renderOutputChanges lists the outputs a plan adds, changes or removes.
func renderOutputChanges(changes []*ir.OutputChange) {
	if len(changes) == 0 {
		return
	}
	fmt.Println("\nChanges to Outputs:")
	for _, oc := range changes {
		switch oc.Action {
		case "create":
			printDiffLine("+", oc.Name, formatValue(oc.After))
		case "update":
			printDiffLine("~", oc.Name, formatValue(oc.Before)+" -> "+formatValue(oc.After))
		case "delete":
			printDiffLine("-", oc.Name, formatValue(oc.Before))
		}
	}
}

func actionVerb(action string) string {
	switch action {
	case "CREATE":
		return "created"
	case "DELETE":
		return "destroyed"
	case "UPDATE":
		return "updated in-place"
	case "REPLACE":
		return "replaced"
	case "READ":
		return "read during apply"
	default:
		return strings.ToLower(action)
	}
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func printDiffLine(op, key, value string) {
	code := ""
	switch op {
	case "+":
		code = "\033[32m"
	case "-":
		code = "\033[31m"
	case "~":
		code = "\033[33m"
	}
	fmt.Printf("%s      %s %s = %s%s\n", colorize(code), op, key, value, colorize("\033[0m"))
}

// diffLine is one attribute line of a change: op is "+", "-" or "~".
type diffLine struct {
	op, key, value string
}

// changeDiffLines lists a change's attribute lines in key order, from its
// structured diff when it has one, otherwise from its properties.
func changeDiffLines(change *ir.ResourceChange) []diffLine {
	switch {
	case len(change.Diff) > 0:
		return propertyDiffLines(change)
	case (change.Action == "CREATE" || change.Action == "READ") && change.Desired != nil:
		return inlineDiffLines(nil, change.Desired.Properties)
	case change.Action == "DELETE" && change.Prior != nil:
		return inlineDiffLines(change.Prior.Properties, nil)
	case change.Desired != nil && change.Prior != nil:
		return inlineDiffLines(change.Prior.Properties, change.Desired.Properties)
	}
	return nil
}

// propertyDiffLines turns a structured property diff into lines.
func propertyDiffLines(change *ir.ResourceChange) []diffLine {
	var lines []diffLine
	for _, key := range sortedKeys(change.Diff) {
		diff := change.Diff[key]
		val := func(v any) string {
			if diff.Sensitive {
				return "(sensitive value)"
			}
			return formatValue(v)
		}
		switch diff.Action {
		case "create":
			if diff.After != nil {
				lines = append(lines, diffLine{"+", key, val(diff.After)})
			}
		case "delete":
			if diff.Before != nil {
				lines = append(lines, diffLine{"-", key, val(diff.Before)})
			}
		case "update":
			line := val(diff.Before) + " -> " + val(diff.After)
			if diff.ForcesReplacement {
				line += " # forces replacement"
			}
			lines = append(lines, diffLine{"~", key, line})
		case "noop":
			// The value is unchanged but the provider found that what it
			// names changed (a docker_image's build context files, a
			// local_file's source).
			if diff.ForcesReplacement {
				lines = append(lines, diffLine{"~", key, val(diff.After) + " # contents changed, forces replacement"})
			} else {
				lines = append(lines, diffLine{"~", key, val(diff.After) + " # contents changed"})
			}
		}
	}
	return lines
}

// inlineDiffLines compares prior and desired property maps.
func inlineDiffLines(prior, desired map[string]any) []diffLine {
	allKeys := make(map[string]bool)
	for k := range prior {
		allKeys[k] = true
	}
	for k := range desired {
		allKeys[k] = true
	}
	var lines []diffLine
	for _, k := range sortedKeys(allKeys) {
		priorVal, inPrior := prior[k]
		desiredVal, inDesired := desired[k]
		switch {
		case !inPrior:
			if desiredVal != nil {
				lines = append(lines, diffLine{"+", k, formatValue(desiredVal)})
			}
		case !inDesired:
			if priorVal != nil {
				lines = append(lines, diffLine{"-", k, formatValue(priorVal)})
			}
		case formatValue(priorVal) != formatValue(desiredVal):
			lines = append(lines, diffLine{"~", k, formatValue(priorVal) + " -> " + formatValue(desiredVal)})
		}
	}
	return lines
}

// colorize returns the ANSI color code, or empty string if --no-color is set.
func colorize(code string) string {
	if noColor || code == "" {
		return ""
	}
	return code
}

// formatValue returns a human-readable, deterministic representation of a value.
// Scalars print as-is (strings quoted); maps and lists print as compact JSON.
func formatValue(v any) string {
	switch val := v.(type) {
	case nil:
		return "null"
	case string:
		// Placeholders print bare, so they don't read as literal values.
		if val == engine.KnownAfterApply || val == sensitiveValue {
			return val
		}
		return fmt.Sprintf("%q", val)
	case bool, int, int64, float64:
		return fmt.Sprintf("%v", val)
	}
	data, err := json.Marshal(jsonFriendly(v))
	if err != nil {
		return fmt.Sprintf("%v", v)
	}
	return string(data)
}

// jsonFriendly converts PKL-decoded map[any]any values into map[string]any.
func jsonFriendly(v any) any {
	switch val := v.(type) {
	case map[any]any:
		m := make(map[string]any, len(val))
		for k, item := range val {
			m[fmt.Sprintf("%v", k)] = jsonFriendly(item)
		}
		return m
	case map[string]any:
		m := make(map[string]any, len(val))
		for k, item := range val {
			m[k] = jsonFriendly(item)
		}
		return m
	case []any:
		out := make([]any, len(val))
		for i, item := range val {
			out[i] = jsonFriendly(item)
		}
		return out
	default:
		return val
	}
}

// renderPlanSummary prints the plan summary counts.
func renderPlanSummary(plan *ir.Plan) {
	fmt.Println("\nPlan Summary:")
	fmt.Printf("  Create:  %d\n", plan.Summary.Create)
	fmt.Printf("  Update:  %d\n", plan.Summary.Update)
	fmt.Printf("  Delete:  %d\n", plan.Summary.Delete)
	fmt.Printf("  Replace: %d\n", plan.Summary.Replace)
	fmt.Printf("  NoOp:    %d\n", plan.Summary.NoOp)
	if plan.Summary.Read > 0 {
		fmt.Printf("  Read:    %d\n", plan.Summary.Read)
	}
	if len(plan.Moves) > 0 {
		fmt.Printf("  Move:    %d\n", len(plan.Moves))
	}
	if len(plan.Forget) > 0 {
		fmt.Printf("  Forget:  %d\n", len(plan.Forget))
	}
	if len(plan.Imports) > 0 {
		fmt.Printf("  Import:  %d\n", len(plan.Imports))
	}
	if len(plan.Protect) > 0 {
		fmt.Printf("  Protect: %d\n", len(plan.Protect))
	}
}

// renderPlanJSON outputs the plan as structured JSON.
func renderPlanJSON(plan *ir.Plan, w io.Writer) error {
	data, err := marshalVersioned(maskedPlan(plan))
	if err != nil {
		return fmt.Errorf("failed to marshal plan: %w", err)
	}
	fmt.Fprintln(w, string(data))
	return nil
}

// renderApplyResultJSON outputs the apply result as structured JSON.
func renderApplyResultJSON(plan *ir.Plan, state *ir.State, w io.Writer) error {
	if jsonEvents != nil {
		jsonEvents.result(plan, state, nil)
		return nil
	}
	result := map[string]any{
		"status":    "succeeded",
		"summary":   planSummaryMap(plan),
		"outputs":   maskValues(state.Outputs, state.SensitiveOutputs),
		"resources": len(state.Resources),
	}
	if checks := engine.EvaluateChecks(plan.Checks, state, nil); len(checks) > 0 {
		result["checks"] = checks
	}
	data, err := marshalVersioned(result)
	if err != nil {
		return fmt.Errorf("failed to marshal result: %w", err)
	}
	fmt.Fprintln(w, string(data))
	return nil
}

// renderDriftChanges prints drift detected during refresh.
func renderDriftChanges(drifted []DriftChange) {
	if len(drifted) == 0 {
		return
	}
	fmt.Printf("\n%sNote: Objects have changed outside of Picklr%s\n\n", colorize("\033[33m"), colorize("\033[0m"))
	fmt.Println("Picklr detected the following changes made outside of Picklr since the")
	fmt.Println("last \"picklr apply\":")
	fmt.Println()

	for _, d := range drifted {
		fmt.Printf("  %s# %s has been changed%s\n", colorize("\033[33m"), d.Address, colorize("\033[0m"))
		switch {
		case d.Deleted:
			fmt.Printf("  %s- %s has been deleted%s\n", colorize("\033[31m"), d.Address, colorize("\033[0m"))
		case len(d.Attributes) > 0:
			for _, a := range d.Attributes {
				fmt.Printf("  %s~ %s: %s -> %s%s\n", colorize("\033[33m"), a.Name, formatValue(a.Recorded), formatValue(a.Live), colorize("\033[0m"))
			}
		default:
			fmt.Printf("  %s~ %s has drifted%s\n", colorize("\033[33m"), d.Address, colorize("\033[0m"))
		}
	}
	fmt.Println()
}

// DriftChange represents a detected drift in a resource.
type DriftChange struct {
	Address string
	Deleted bool
	// Outputs is set when the provider reported different outputs.
	Outputs bool
	// Attributes are the configured attributes whose live values differ.
	Attributes []AttributeDrift
}

// AttributeDrift is one attribute changed outside of Picklr.
type AttributeDrift struct {
	Name     string
	Recorded any
	Live     any
}

// cliOutput writes to stdout by default, allowing JSON mode switching.
func cliOutput() io.Writer {
	return os.Stdout
}

// refreshStateInPlace reads all resources from their providers and updates state in place.
// Returns a list of drift changes detected, and an error naming the
// resources that couldn't be read: planning against them would use stale
// state.
func refreshStateInPlace(ctx context.Context, st *ir.State, registry *provider.Registry) ([]DriftChange, error) {
	var drifted []DriftChange
	var failed []string

	// Resources that no longer exist leave the state, so the plan recreates them.
	kept := st.Resources[:0]
	defer func() { st.Resources = kept }()
	for _, rd := range readResources(ctx, st, registry) {
		res := rd.res
		if rd.noProvider != nil || rd.err != nil {
			failed = append(failed, fmt.Sprintf("%s (%v)", res.Address(), errors.Join(rd.noProvider, rd.err)))
		}
		if !rd.selected || rd.noProvider != nil || rd.err != nil {
			kept = append(kept, res)
			continue
		}
		d := rd.drift
		if !d.Deleted {
			kept = append(kept, res)
		}
		if d.Deleted || d.Outputs || len(d.Attributes) > 0 {
			drifted = append(drifted, d)
		}
	}

	if len(failed) > 0 {
		return nil, fmt.Errorf("refreshing state: %d resource(s) could not be read: %s", len(failed), strings.Join(failed, "; "))
	}
	return drifted, nil
}

// refreshResource reads one resource from its provider and updates res in
// place: live attribute values replace the recorded inputs (so the next plan
// restores the configuration) and the provider's state replaces the
// outputs. The result describes what changed; Deleted means the resource is
// gone and the caller should drop it from state.
func refreshResource(ctx context.Context, res *ir.ResourceState, prov pb.ProviderServer) (DriftChange, error) {
	d := DriftChange{Address: fmt.Sprintf("%s.%s", res.Type, res.Name)}

	var resourceID string
	if id, ok := res.Outputs["id"]; ok {
		resourceID = fmt.Sprintf("%v", id)
	}
	var outputsJSON, inputsJSON []byte
	if res.Outputs != nil {
		outputsJSON, _ = json.Marshal(res.Outputs)
	}
	if res.Inputs != nil {
		inputsJSON, _ = json.Marshal(res.Inputs)
	}

	resp, err := prov.Read(ctx, &pb.ReadRequest{
		Type:              res.Type,
		Id:                resourceID,
		CurrentStateJson:  outputsJSON,
		CurrentInputsJson: inputsJSON,
	})
	if err != nil {
		return d, err
	}
	if !resp.Exists {
		d.Deleted = true
		return d, nil
	}

	if len(resp.NewStateJson) > 0 {
		var newOutputs map[string]any
		if err := json.Unmarshal(resp.NewStateJson, &newOutputs); err == nil {
			if fmt.Sprintf("%v", newOutputs) != fmt.Sprintf("%v", res.Outputs) {
				d.Outputs = true
				res.Outputs = newOutputs
			}
		}
	}

	if len(resp.NewInputsJson) > 0 {
		var live map[string]any
		if err := json.Unmarshal(resp.NewInputsJson, &live); err == nil {
			for _, k := range sortedKeys(live) {
				if !sameValue(res.Inputs[k], live[k]) {
					a := AttributeDrift{Name: k, Recorded: res.Inputs[k], Live: live[k]}
					if isSensitive(res.Sensitive, k) {
						a.Recorded, a.Live = sensitiveValue, sensitiveValue
					}
					d.Attributes = append(d.Attributes, a)
				}
			}
			if len(d.Attributes) > 0 {
				res.Inputs = live
				res.InputsHash = state.HashInputs(live)
			}
		}
	}
	return d, nil
}

// sameValue compares values by their JSON encoding, so 3 and 3.0 match.
func sameValue(a, b any) bool {
	aj, err1 := json.Marshal(a)
	bj, err2 := json.Marshal(b)
	return err1 == nil && err2 == nil && string(aj) == string(bj)
}

// renderCheckResults prints a line counting the checks' outcomes, then one
// line for each check that failed or isn't known yet.
func renderCheckResults(results []*ir.CheckResult) {
	if len(results) == 0 {
		return
	}
	passed, failed, unknown := countChecks(results)
	line := fmt.Sprintf("Checks: %d passed", passed)
	if failed > 0 {
		line += fmt.Sprintf(", %d failed", failed)
	}
	if unknown > 0 {
		line += fmt.Sprintf(", %d not known yet", unknown)
	}
	fmt.Println("\n" + line + ".")
	for _, r := range results {
		switch r.Status {
		case "fail":
			fmt.Printf("  %sWarning: check %s failed: %s%s\n", colorize("\033[33m"), r.Name, r.Message, colorize("\033[0m"))
		case "unknown":
			fmt.Printf("  check %s: %s\n", r.Name, r.Message)
		}
	}
}

// countChecks counts passed, failed and unknown check results.
func countChecks(results []*ir.CheckResult) (passed, failed, unknown int) {
	for _, r := range results {
		switch r.Status {
		case "pass":
			passed++
		case "fail":
			failed++
		default:
			unknown++
		}
	}
	return passed, failed, unknown
}

// providerChange reports a replacement that moves a resource to another
// provider configuration, with the old and new configuration names.
func providerChange(c *ir.ResourceChange) (from, to string, ok bool) {
	if c.Action != "REPLACE" || c.Prior == nil || c.Desired == nil {
		return "", "", false
	}
	from, to = c.Prior.Provider, c.Desired.Provider
	return from, to, from != "" && to != "" && from != to
}
