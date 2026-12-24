package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/picklr-io/picklr/internal/ir"
	"github.com/picklr-io/picklr/internal/logging"
	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

const defaultParallelism = 10

// ApplyEvent represents a progress event during apply.
type ApplyEvent struct {
	Address  string
	Action   string
	Status   string // "started", "completed", "failed"
	Duration time.Duration
	Error    error
}

// ApplyCallback is called for each apply event if set.
type ApplyCallback func(event ApplyEvent)

// ApplyPlan executes a plan and updates the state.
func (e *Engine) ApplyPlan(ctx context.Context, plan *ir.Plan, state *ir.State) (*ir.State, error) {
	return e.ApplyPlanWithCallback(ctx, plan, state, nil)
}

// ApplyPlanWithCallback executes a plan with progress event callbacks.
// It applies resources in parallel respecting dependency ordering.
// If e.ContinueOnError is true, apply will continue past individual resource
// failures and return an aggregated error at the end.
func (e *Engine) ApplyPlanWithCallback(ctx context.Context, plan *ir.Plan, state *ir.State, callback ApplyCallback) (*ir.State, error) {
	var mu sync.Mutex
	var errs []error

	var (
		checkpointMu            sync.Mutex
		checkpointSeq, savedSeq int
		checkpointFailed        bool
	)
	// checkpoint hands a copy of the state to e.Checkpoint, skipping a copy
	// older than one already saved.
	checkpoint := func() {
		if e.Checkpoint == nil {
			return
		}
		mu.Lock()
		checkpointSeq++
		seq, snapshot := checkpointSeq, state.Clone()
		mu.Unlock()
		checkpointMu.Lock()
		defer checkpointMu.Unlock()
		if seq <= savedSeq {
			return
		}
		savedSeq = seq
		if err := e.Checkpoint(snapshot); err != nil && !checkpointFailed {
			checkpointFailed = true
			logging.Logger().Warn("failed to save state during apply; it is saved when the apply ends", "error", err)
		}
	}
	emit := func(event ApplyEvent) {
		if callback != nil {
			callback(event)
		}
		if event.Status == "completed" {
			checkpoint()
		}
	}

	// Saved plans carry the provider settings they were made with.
	if len(plan.Providers) > 0 {
		for _, imp := range plan.Imports {
			if err := e.registry.LoadProvider(imp.Resource.Provider); err != nil {
				return nil, err
			}
		}
		for _, change := range plan.Changes {
			for _, r := range []*ir.Resource{change.Desired, change.Prior} {
				if r != nil && r.Provider != "" {
					if err := e.registry.LoadProvider(r.Provider); err != nil {
						return nil, err
					}
				}
			}
		}
		if err := e.registry.Configure(ctx, plan.Providers); err != nil {
			return nil, err
		}
		state.Providers = plan.Providers
	}

	// Make the plan's moves in state first (a move already made is skipped).
	for _, m := range plan.Moves {
		if _, err := MoveResource(state, m.From, m.To); err != nil {
			return state, fmt.Errorf("moved: %w", err)
		}
	}

	for _, addr := range plan.Forget {
		ForgetResource(state, addr)
	}

	// Import the plan's resources (one imported since is skipped).
	for _, imp := range plan.Imports {
		if stateHas(state, imp.Address()) {
			continue
		}
		imported, err := e.ImportResource(ctx, imp.Resource, imp.ID)
		if err != nil {
			return state, fmt.Errorf("import %s: %w", imp.Address(), err)
		}
		state.Resources = append(state.Resources, imported)
		emit(ApplyEvent{Address: imp.Address(), Action: "IMPORT", Status: "completed"})
	}

	state.Data = nil
	for _, d := range plan.Data {
		state.Data = append(state.Data, DataState(d))
	}

	for _, p := range plan.Protect {
		for _, r := range state.Resources {
			if r.Address() == p.Address {
				r.PreventDestroy = p.PreventDestroy
			}
		}
	}

	// Build a lookup map for existing resources in state by address
	stateIndex := make(map[string]int)
	for i, res := range state.Resources {
		addr := fmt.Sprintf("%s.%s", res.Type, res.Name)
		stateIndex[addr] = i
	}

	// Replacements that depend on each other are destroyed up front, in
	// reverse dependency order, and then created like any other resource.
	predestroy, changes := splitReplacements(plan.Changes, state)
	if len(predestroy) > 0 {
		if err := e.applyParallel(ctx, predestroy, state, &stateIndex, &mu, emit); err != nil {
			return state, err
		}
	}

	// Group changes: separate creates/updates from deletes
	var createUpdates, deletes []*ir.ResourceChange
	for _, change := range changes {
		if change.Action == "DELETE" {
			deletes = append(deletes, change)
		} else {
			createUpdates = append(createUpdates, change)
		}
	}

	// Build dependency graph for parallel execution of creates/updates
	if len(createUpdates) > 1 {
		if err := e.applyParallel(ctx, createUpdates, state, &stateIndex, &mu, emit); err != nil {
			if !e.ContinueOnError {
				return state, err
			}
			errs = append(errs, err)
		}
	} else {
		// Single change or empty - apply sequentially
		for _, change := range createUpdates {
			if err := stopErr(ctx); err != nil {
				return state, fmt.Errorf("apply cancelled: %w", err)
			}
			start := time.Now()
			emit(ApplyEvent{Address: change.Address, Action: change.Action, Status: "started"})
			if err := e.applyChange(ctx, change, state, &stateIndex, &mu); err != nil {
				emit(ApplyEvent{Address: change.Address, Action: change.Action, Status: "failed", Duration: time.Since(start), Error: err})
				if !e.ContinueOnError {
					return state, err
				}
				errs = append(errs, err)
				continue
			}
			emit(ApplyEvent{Address: change.Address, Action: change.Action, Status: "completed", Duration: time.Since(start)})
		}
	}

	// Apply deletes (reverse dependency order, parallel where possible)
	if len(deletes) > 1 {
		if err := e.applyParallel(ctx, deletes, state, &stateIndex, &mu, emit); err != nil {
			if !e.ContinueOnError {
				return state, err
			}
			errs = append(errs, err)
		}
	} else {
		for _, change := range deletes {
			if err := stopErr(ctx); err != nil {
				return state, fmt.Errorf("apply cancelled: %w", err)
			}
			start := time.Now()
			emit(ApplyEvent{Address: change.Address, Action: change.Action, Status: "started"})
			if err := e.applyChange(ctx, change, state, &stateIndex, &mu); err != nil {
				emit(ApplyEvent{Address: change.Address, Action: change.Action, Status: "failed", Duration: time.Since(start), Error: err})
				if !e.ContinueOnError {
					return state, err
				}
				errs = append(errs, err)
				continue
			}
			emit(ApplyEvent{Address: change.Address, Action: change.Action, Status: "completed", Duration: time.Since(start)})
		}
	}

	state.Serial++
	if plan.Outputs != nil {
		if resolved, ok := resolveReferences(normalizeValue(plan.Outputs), state).(map[string]any); ok {
			for _, name := range sortedNames(resolved) {
				// A resource a targeted apply skipped resolves later; one in
				// state without the attribute never will.
				if ref := unresolvedReference(resolved[name]); ref != "" && stateHas(state, ptrRefToAddr(ref)) {
					errs = append(errs, fmt.Errorf("output %s: reference %s didn't resolve: %s has no attribute %q", name, ref, ptrRefToAddr(ref), refAttribute(ref)))
				}
			}
			state.Outputs = resolved
		}
		state.SensitiveOutputs = plan.SensitiveOutputs
	}
	for _, oc := range plan.OutputChanges {
		if oc.Action == "delete" {
			delete(state.Outputs, oc.Name)
		}
	}

	if len(errs) > 0 {
		return state, fmt.Errorf("%d resource(s) failed: %w", len(errs), errors.Join(errs...))
	}

	return state, nil
}

// applyParallel applies changes concurrently, respecting the dependency order
// embedded in the plan (which is already topologically sorted).
func (e *Engine) applyParallel(ctx context.Context, changes []*ir.ResourceChange, state *ir.State, stateIndex *map[string]int, mu *sync.Mutex, emit func(ApplyEvent)) error {
	// Build a mini dependency graph from the changes
	// The plan is already in dependency order, so we can use the position
	// to determine which resources can run in parallel.
	changeMap := make(map[string]*ir.ResourceChange)
	for _, c := range changes {
		changeMap[c.Address] = c
	}

	// Track dependencies: for each change, find which other changes it depends on
	deps := make(map[string]map[string]bool)
	for _, c := range changes {
		deps[c.Address] = make(map[string]bool)
		if c.Desired != nil {
			// Check DependsOn
			for _, d := range c.Desired.DependsOn {
				if _, ok := changeMap[d]; ok {
					deps[c.Address][d] = true
				}
			}
			// Check ptr:// references
			refs := extractPtrRefs(c.Desired.Properties)
			for _, ref := range refs {
				depAddr := ptrRefToAddr(ref)
				if _, ok := changeMap[depAddr]; ok {
					deps[c.Address][depAddr] = true
				}
			}
		}
	}

	// Deletions run in reverse dependency order: a resource is only destroyed
	// after everything recorded in state as depending on it has been destroyed.
	mu.Lock()
	for _, res := range state.Resources {
		dependent := fmt.Sprintf("%s.%s", res.Type, res.Name)
		dc, ok := changeMap[dependent]
		if !ok || dc.Action != "DELETE" {
			continue
		}
		for _, dep := range res.Dependencies {
			if c, ok := changeMap[dep]; ok && c.Action == "DELETE" {
				deps[dep][dependent] = true
			}
		}
	}
	mu.Unlock()

	// Parallel execution using a semaphore and dependency tracking
	completed := make(map[string]bool)
	failed := make(map[string]bool)
	completedMu := sync.Mutex{}
	completedCond := sync.NewCond(&completedMu)
	var firstErr error
	var allErrs []error
	parallelism := e.Parallelism
	if parallelism < 1 {
		parallelism = defaultParallelism
	}
	sem := make(chan struct{}, parallelism)

	var wg sync.WaitGroup

	for _, change := range changes {
		wg.Add(1)
		go func(c *ir.ResourceChange) {
			defer wg.Done()

			// Wait for dependencies to complete
			completedMu.Lock()
			for {
				if firstErr != nil && !e.ContinueOnError {
					completedMu.Unlock()
					return
				}
				allDepsReady := true
				depFailed := false
				for dep := range deps[c.Address] {
					if failed[dep] {
						depFailed = true
						break
					}
					if !completed[dep] {
						allDepsReady = false
						break
					}
				}
				// If a dependency failed, skip this resource
				if depFailed {
					failed[c.Address] = true
					completedMu.Unlock()
					completedCond.Broadcast()
					return
				}
				if allDepsReady {
					break
				}
				completedCond.Wait()
			}
			completedMu.Unlock()

			if err := stopErr(ctx); err != nil {
				completedMu.Lock()
				if firstErr == nil {
					firstErr = fmt.Errorf("apply cancelled: %w", err)
				}
				completedMu.Unlock()
				completedCond.Broadcast()
				return
			}

			// Acquire semaphore slot
			sem <- struct{}{}
			defer func() { <-sem }()

			start := time.Now()
			emit(ApplyEvent{Address: c.Address, Action: c.Action, Status: "started"})

			if err := e.applyChange(ctx, c, state, stateIndex, mu); err != nil {
				emit(ApplyEvent{Address: c.Address, Action: c.Action, Status: "failed", Duration: time.Since(start), Error: err})
				completedMu.Lock()
				if firstErr == nil {
					firstErr = err
				}
				allErrs = append(allErrs, err)
				failed[c.Address] = true
				completedMu.Unlock()
				completedCond.Broadcast()
				return
			}

			emit(ApplyEvent{Address: c.Address, Action: c.Action, Status: "completed", Duration: time.Since(start)})

			completedMu.Lock()
			completed[c.Address] = true
			completedMu.Unlock()
			completedCond.Broadcast()
		}(change)
	}

	wg.Wait()

	if e.ContinueOnError && len(allErrs) > 0 {
		return fmt.Errorf("%d resource(s) failed: %w", len(allErrs), errors.Join(allErrs...))
	}
	if firstErr != nil {
		return firstErr
	}
	return nil
}

func (e *Engine) applyChange(ctx context.Context, change *ir.ResourceChange, state *ir.State, stateIndex *map[string]int, mu *sync.Mutex) error {
	addr := change.Address
	logging.Debug("applying change", "address", addr, "action", change.Action)
	if change.Action == "READ" {
		return e.applyRead(ctx, change, state, mu)
	}

	// Apply per-resource timeout if configured
	var timeout time.Duration
	if change.Desired != nil && change.Desired.Timeout != "" {
		if d, err := time.ParseDuration(change.Desired.Timeout); err == nil {
			timeout = d
		}
	}
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var desiredJSON []byte
	var priorJSON, priorInputsJSON []byte
	var name, typ string

	if change.Desired != nil {
		name = change.Desired.Name
		typ = change.Desired.Type
		props := normalizeValue(change.Desired.Properties)
		mu.Lock()
		resolvedProps := resolveReferences(props, state)
		mu.Unlock()
		if ref := unresolvedReference(resolvedProps); ref != "" {
			return fmt.Errorf("%s: reference %s didn't resolve: its resource isn't in state or has no attribute %q", addr, ref, refAttribute(ref))
		}
		desiredJSON, _ = json.Marshal(resolvedProps)
	} else if change.Prior != nil {
		name = change.Prior.Name
		typ = change.Prior.Type
	}

	mu.Lock()
	if idx, ok := (*stateIndex)[addr]; ok {
		priorState := state.Resources[idx]
		if priorState.Outputs != nil {
			priorJSON, _ = json.Marshal(normalizeValue(priorState.Outputs))
		}
		if priorState.Inputs != nil {
			priorInputsJSON, _ = json.Marshal(normalizeValue(priorState.Inputs))
		}
	}
	mu.Unlock()

	provName := "null"
	if change.Desired != nil {
		provName = change.Desired.Provider
	} else if change.Prior != nil {
		provName = change.Prior.Provider
	}

	prov, err := e.registry.Get(provName)
	if err != nil {
		return fmt.Errorf("provider not found: %s", provName)
	}

	retryPolicy := DefaultRetryPolicy()

	switch change.Action {
	case "CREATE", "UPDATE", "REPLACE":
		replace := change.Action == "REPLACE" && len(priorJSON) > 0
		createFirst := replace && change.Desired.Lifecycle != nil && change.Desired.Lifecycle.CreateBeforeDestroy
		deletePrior := func() error {
			priorType := typ
			if change.Prior != nil && change.Prior.Type != "" {
				priorType = change.Prior.Type
			}
			var priorID string
			var priorOutputs map[string]any
			if err := json.Unmarshal(priorJSON, &priorOutputs); err == nil {
				if id, ok := priorOutputs["id"]; ok {
					priorID = fmt.Sprintf("%v", id)
				}
			}
			// The old resource belongs to the provider configuration it was
			// made with, which differs when the resource moved to another.
			deleter := prov
			if change.Prior != nil && change.Prior.Provider != "" && change.Prior.Provider != provName {
				if err := e.registry.LoadProvider(change.Prior.Provider); err != nil {
					return fmt.Errorf("replace failed for %s: %w", addr, err)
				}
				p, err := e.registry.Get(change.Prior.Provider)
				if err != nil {
					return fmt.Errorf("replace failed for %s: provider not found: %s", addr, change.Prior.Provider)
				}
				deleter = p
			}
			err := RetryWithBackoff(ctx, retryPolicy, func() error {
				_, deleteErr := deleter.Delete(ctx, &pb.DeleteRequest{
					Type:             priorType,
					Id:               priorID,
					CurrentStateJson: priorJSON,
				})
				return deleteErr
			}, IsTransientError)
			if err != nil {
				return fmt.Errorf("replace failed for %s: destroying the old resource: %w", addr, err)
			}
			return nil
		}

		// A replacement destroys the old resource and creates a new one; the
		// provider sees a plain create. With createBeforeDestroy the order flips.
		applyPrior, applyPriorInputs := priorJSON, priorInputsJSON
		if change.Action == "CREATE" {
			// Recreating a resource that vanished: the provider must not see
			// the old state as something to update.
			applyPrior, applyPriorInputs = nil, nil
		}
		if replace {
			applyPrior, applyPriorInputs = nil, nil
			if !createFirst {
				if err := deletePrior(); err != nil {
					return err
				}
			}
		}

		var resp *pb.ApplyResponse
		err := RetryWithBackoff(ctx, retryPolicy, func() error {
			var applyErr error
			resp, applyErr = prov.Apply(ctx, &pb.ApplyRequest{
				Type:              typ,
				Name:              name,
				DesiredConfigJson: desiredJSON,
				PriorStateJson:    applyPrior,
				PriorInputsJson:   applyPriorInputs,
			})
			return applyErr
		}, IsTransientError)
		if err != nil {
			return fmt.Errorf("apply failed for %s: %w", addr, err)
		}

		if createFirst {
			if err := deletePrior(); err != nil {
				return err
			}
		}

		var outputs map[string]any
		if len(resp.NewStateJson) > 0 {
			if err := json.Unmarshal(resp.NewStateJson, &outputs); err != nil {
				return fmt.Errorf("failed to unmarshal state: %w", err)
			}
		}

		// References to data sources read during apply are recorded with
		// the values found, as the next plan substitutes them.
		inputs := change.Desired.Properties
		mu.Lock()
		if len(state.Data) > 0 {
			read := make(map[string]*ir.ResourceState, len(state.Data))
			for _, d := range state.Data {
				read[d.Address()] = d
			}
			if sub, err := substituteData(normalizeValue(inputs), read); err == nil {
				inputs, _ = sub.(map[string]any)
			}
		}
		mu.Unlock()
		newResState := &ir.ResourceState{
			Type:           typ,
			Name:           name,
			Provider:       provName,
			Inputs:         inputs,
			Outputs:        outputs,
			Dependencies:   ResourceDependencies(change.Desired),
			Sensitive:      change.Desired.SensitiveProperties,
			PreventDestroy: preventsDestroy(change.Desired),
		}

		mu.Lock()
		if idx, ok := (*stateIndex)[addr]; ok {
			state.Resources[idx] = newResState
		} else {
			(*stateIndex)[addr] = len(state.Resources)
			state.Resources = append(state.Resources, newResState)
		}
		mu.Unlock()
		if err := testPostconditions(addr, change.Desired, newResState); err != nil {
			return err
		}

	case "DELETE":
		var resourceID string
		mu.Lock()
		if idx, ok := (*stateIndex)[addr]; ok {
			if id, exists := state.Resources[idx].Outputs["id"]; exists {
				resourceID = fmt.Sprintf("%v", id)
			}
		}
		mu.Unlock()

		err := RetryWithBackoff(ctx, retryPolicy, func() error {
			_, deleteErr := prov.Delete(ctx, &pb.DeleteRequest{
				Type:             typ,
				Id:               resourceID,
				CurrentStateJson: priorJSON,
			})
			return deleteErr
		}, IsTransientError)
		if err != nil {
			return fmt.Errorf("delete failed for %s: %w", addr, err)
		}

		mu.Lock()
		if idx, ok := (*stateIndex)[addr]; ok {
			state.Resources = append(state.Resources[:idx], state.Resources[idx+1:]...)
			// Rebuild index after removal
			*stateIndex = make(map[string]int)
			for i, res := range state.Resources {
				a := fmt.Sprintf("%s.%s", res.Type, res.Name)
				(*stateIndex)[a] = i
			}
		}
		mu.Unlock()
	}

	return nil
}

func resolveReferences(val any, state *ir.State) any {
	switch v := val.(type) {
	case string:
		if len(v) > 6 && v[:6] == "ptr://" {
			for _, res := range append(append([]*ir.ResourceState(nil), state.Resources...), state.Data...) {
				matchPrefix := fmt.Sprintf("ptr://%s/%s/", res.Type, res.Name)
				if len(v) > len(matchPrefix) && v[:len(matchPrefix)] == matchPrefix {
					if val, ok := lookupAttribute(res, v[len(matchPrefix):]); ok {
						return val
					}
					return v
				}
			}
		}
		return v
	case map[string]any:
		newMap := make(map[string]any)
		for k, v := range v {
			newMap[k] = resolveReferences(v, state)
		}
		return newMap
	case []any:
		newSlice := make([]any, len(v))
		for i, v := range v {
			newSlice[i] = resolveReferences(v, state)
		}
		return newSlice
	default:
		return v
	}
}
