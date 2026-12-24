package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/picklr-io/picklr/internal/ir"
	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

// readData reads a data source. References in its settings resolve
// against state and the data sources read before it; a reference to a
// resource that doesn't exist yet can't be read at plan time.
func (e *Engine) readData(ctx context.Context, res *ir.Resource, state *ir.State, data map[string]*ir.ResourceState, pending map[string]bool) (*ir.DataRead, error) {
	addr := resourceAddr(res)
	props, err := substituteData(normalizeValue(res.Properties), data)
	if err != nil {
		return nil, fmt.Errorf("data source %s: %w", addr, err)
	}
	resolved, _ := resolveReferences(props, state).(map[string]any)
	if ref := unresolvedReference(resolved); ref != "" {
		dep := ptrRefToAddr(ref)
		if pending[dep] || !stateHas(state, dep) {
			return nil, fmt.Errorf("data source %s references %s, which doesn't exist yet: data sources are read while planning", addr, ref)
		}
		return nil, fmt.Errorf("data source %s: reference %s doesn't resolve: %s has no attribute %q", addr, ref, dep, refAttribute(ref))
	}
	prov, err := e.registry.Get(res.Provider)
	if err != nil {
		return nil, err
	}
	config, err := json.Marshal(resolved)
	if err != nil {
		return nil, fmt.Errorf("data source %s: %w", addr, err)
	}
	resp, err := prov.ReadData(ctx, &pb.ReadDataRequest{Type: res.Type, ConfigJson: config})
	if err != nil {
		return nil, fmt.Errorf("reading data source %s: %w", addr, err)
	}
	outputs := map[string]any{}
	if len(resp.StateJson) > 0 {
		if err := json.Unmarshal(resp.StateJson, &outputs); err != nil {
			return nil, fmt.Errorf("data source %s: failed to parse provider response: %w", addr, err)
		}
	}
	read := *res
	read.Properties = resolved
	return &ir.DataRead{Address: addr, Resource: &read, Outputs: outputs}, nil
}

// dataState is a data source's read as it is recorded in state.
func dataState(d *ir.DataRead) *ir.ResourceState {
	return &ir.ResourceState{
		Type:     d.Resource.Type,
		Name:     d.Resource.Name,
		Provider: d.Resource.Provider,
		Inputs:   d.Resource.Properties,
		Outputs:  d.Outputs,
	}
}

// substituteData replaces references to data sources already read with
// the values they found, so a changed lookup result is a change to the
// resources (and outputs) that use it.
func substituteData(v any, data map[string]*ir.ResourceState) (any, error) {
	switch val := v.(type) {
	case string:
		if !strings.HasPrefix(val, "ptr://") {
			return val, nil
		}
		d, ok := data[ptrRefToAddr(val)]
		if !ok {
			return val, nil
		}
		attr := refAttribute(val)
		out, ok := d.Outputs[attr]
		if !ok {
			return nil, fmt.Errorf("reference %s doesn't resolve: data source %s has no attribute %q", val, d.Address(), attr)
		}
		return out, nil
	case map[string]any:
		out := make(map[string]any, len(val))
		for k, item := range val {
			s, err := substituteData(item, data)
			if err != nil {
				return nil, err
			}
			out[k] = s
		}
		return out, nil
	case []any:
		out := make([]any, len(val))
		for i, item := range val {
			s, err := substituteData(item, data)
			if err != nil {
				return nil, err
			}
			out[i] = s
		}
		return out, nil
	default:
		return v, nil
	}
}

// withDataValues returns res with references to data sources replaced by
// what they read.
func withDataValues(res *ir.Resource, data map[string]*ir.ResourceState) (*ir.Resource, error) {
	if len(data) == 0 {
		return res, nil
	}
	props, err := substituteData(normalizeValue(res.Properties), data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", resourceAddr(res), err)
	}
	m, _ := props.(map[string]any)
	out := *res
	out.Properties = m
	return &out, nil
}
