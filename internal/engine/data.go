package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"github.com/picklr-io/picklr/internal/ir"
	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

// readData reads a data source. References in its settings resolve
// against state and the data sources read before it. A data source that
// references a resource being created or replaced (or another data source
// read during apply) can't be read yet: readData returns nil, and the
// plan reads it during apply instead.
func (e *Engine) readData(ctx context.Context, res *ir.Resource, state *ir.State, data map[string]*ir.ResourceState, pending map[string]bool) (*ir.DataRead, error) {
	addr := resourceAddr(res)
	props, err := substituteData(normalizeValue(res.Properties), data)
	if err != nil {
		return nil, fmt.Errorf("data source %s: %w", addr, err)
	}
	resolved, _ := resolveReferences(props, state).(map[string]any)
	if ref := unresolvedReference(resolved); ref != "" {
		dep := ptrRefToAddr(ref)
		if pending[dep] {
			return nil, nil
		}
		if !stateHas(state, dep) {
			return nil, fmt.Errorf("data source %s references %s, but %s isn't in state or the configuration", addr, ref, dep)
		}
		return nil, fmt.Errorf("data source %s: reference %s doesn't resolve: %s has no attribute %q", addr, ref, dep, refAttribute(ref))
	}
	return e.callReadData(ctx, res, resolved)
}

// callReadData asks the provider to read a data source with resolved
// settings.
func (e *Engine) callReadData(ctx context.Context, res *ir.Resource, resolved map[string]any) (*ir.DataRead, error) {
	if res.Type == RemoteStateType {
		return e.readRemoteState(ctx, res, resolved)
	}
	addr := resourceAddr(res)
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

// applyRead reads a data source the plan deferred to apply, now that the
// resources it references exist, and records it in state.
func (e *Engine) applyRead(ctx context.Context, change *ir.ResourceChange, state *ir.State, mu *sync.Mutex) error {
	mu.Lock()
	resolved, _ := resolveReferences(normalizeValue(change.Desired.Properties), state).(map[string]any)
	mu.Unlock()
	if ref := unresolvedReference(resolved); ref != "" {
		return fmt.Errorf("data source %s: reference %s didn't resolve", change.Address, ref)
	}
	read, err := e.callReadData(ctx, change.Desired, resolved)
	if err != nil {
		return err
	}
	mu.Lock()
	defer mu.Unlock()
	rs := DataState(read)
	for i, d := range state.Data {
		if d.Address() == change.Address {
			state.Data[i] = rs
			return nil
		}
	}
	state.Data = append(state.Data, rs)
	return nil
}

// DataState is a data source's read as it is recorded in state.
func DataState(d *ir.DataRead) *ir.ResourceState {
	return &ir.ResourceState{
		Type:     d.Resource.Type,
		Name:     d.Resource.Name,
		Provider: d.Resource.Provider,
		Inputs:   d.Resource.Properties,
		Outputs:  d.Outputs,
		// Data sources mark attributes sensitive themselves, e.g. a remote
		// state's sensitive outputs.
		Sensitive: d.Resource.SensitiveProperties,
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
		out, ok := lookupIn(d.Outputs, attr)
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
	if keys := sensitiveDataKeys(normalizeValue(res.Properties), data); len(keys) > 0 {
		out.SensitiveProperties = append(append([]string{}, res.SensitiveProperties...), keys...)
	}
	return &out, nil
}

// sensitiveDataKeys lists the keys of props whose values refer to a
// sensitive attribute of a data source, so they are masked too.
func sensitiveDataKeys(props any, data map[string]*ir.ResourceState) []string {
	m, ok := props.(map[string]any)
	if !ok {
		return nil
	}
	var keys []string
	for _, k := range sortedNames(m) {
		for _, ref := range extractPtrRefs(m[k]) {
			if d, ok := data[ptrRefToAddr(ref)]; ok && sensitiveAttribute(d.Sensitive, refAttribute(ref)) {
				keys = append(keys, k)
				break
			}
		}
	}
	return keys
}

// RereadData reads a data source again with the settings state recorded
// for it, for refresh.
func (e *Engine) RereadData(ctx context.Context, d *ir.ResourceState) (*ir.ResourceState, error) {
	inputs, _ := normalizeValue(d.Inputs).(map[string]any)
	res := &ir.Resource{Type: d.Type, Name: d.Name, Provider: d.Provider, Properties: inputs}
	read, err := e.callReadData(ctx, res, inputs)
	if err != nil {
		return nil, err
	}
	return DataState(read), nil
}
