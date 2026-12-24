package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"

	"github.com/picklr-io/picklr/internal/ir"
	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

// ConfiguredResource returns the resource the configuration declares at
// addr, expanded and with its dependencies resolved as planning would.
func ConfiguredResource(cfg *ir.Config, addr string) (*ir.Resource, error) {
	resources := ExpandForEach(cfg.Resources)
	dag, err := BuildDAG(resources)
	if err != nil {
		return nil, fmt.Errorf("failed to build dependency graph: %w", err)
	}
	for _, res := range resources {
		if resourceAddr(res) == addr {
			deps := append([]string(nil), dag.Dependencies(addr)...)
			sort.Strings(deps)
			res.DependsOn = deps
			return res, nil
		}
	}
	return nil, fmt.Errorf("%s isn't in the configuration: add it first, so import can record its settings", addr)
}

// ImportResource looks up the existing resource with the given cloud ID and
// returns its state: the provider's outputs, and the configured properties
// as inputs, with the live values the provider can read laid over them. So
// the next plan is a no-op, or an in-place update where the live resource
// differs from the configuration, rather than a replacement.
func (e *Engine) ImportResource(ctx context.Context, res *ir.Resource, id string) (*ir.ResourceState, error) {
	if err := e.registry.LoadProvider(res.Provider); err != nil {
		return nil, fmt.Errorf("failed to load provider %s: %w", res.Provider, err)
	}
	prov, err := e.registry.Get(res.Provider)
	if err != nil {
		return nil, fmt.Errorf("provider not available: %w", err)
	}
	inputsJSON, err := json.Marshal(normalizeValue(res.Properties))
	if err != nil {
		return nil, fmt.Errorf("failed to marshal inputs: %w", err)
	}
	addr := resourceAddr(res)
	resp, err := prov.Read(ctx, &pb.ReadRequest{Type: res.Type, Id: id, CurrentInputsJson: inputsJSON})
	if err != nil {
		return nil, fmt.Errorf("failed to read %s: %w", addr, err)
	}
	if !resp.Exists {
		return nil, fmt.Errorf("%s with id %s does not exist", res.Type, id)
	}

	outputs := map[string]any{}
	if len(resp.NewStateJson) > 0 {
		if err := json.Unmarshal(resp.NewStateJson, &outputs); err != nil {
			return nil, fmt.Errorf("failed to parse provider response: %w", err)
		}
	}
	inputs := res.Properties
	if len(resp.NewInputsJson) > 0 {
		var live map[string]any
		if err := json.Unmarshal(resp.NewInputsJson, &live); err != nil {
			return nil, fmt.Errorf("failed to parse live inputs: %w", err)
		}
		inputs = live
	}
	return &ir.ResourceState{
		Type:           res.Type,
		Name:           res.Name,
		Provider:       res.Provider,
		Inputs:         inputs,
		Outputs:        outputs,
		Dependencies:   ResourceDependencies(res),
		Sensitive:      res.SensitiveProperties,
		PreventDestroy: preventsDestroy(res),
	}, nil
}

// AdoptResource records a resource that already exists, from its
// configuration and outputs another tool recorded, without asking the
// provider: the configured properties become its inputs, as if Picklr had
// applied them. migrate-from-terraform uses it, so the first plan of a
// migrated resource is a no-op rather than a replacement; refresh then
// reads the live values the provider can check.
func AdoptResource(res *ir.Resource, outputs map[string]any) *ir.ResourceState {
	if outputs == nil {
		outputs = map[string]any{}
	}
	return &ir.ResourceState{
		Type:           res.Type,
		Name:           res.Name,
		Provider:       res.Provider,
		Inputs:         res.Properties,
		Outputs:        outputs,
		Dependencies:   ResourceDependencies(res),
		Sensitive:      res.SensitiveProperties,
		PreventDestroy: preventsDestroy(res),
	}
}

// stateHas reports whether state holds the resource at addr.
func stateHas(state *ir.State, addr string) bool {
	for _, r := range state.Resources {
		if r.Address() == addr {
			return true
		}
	}
	return false
}
