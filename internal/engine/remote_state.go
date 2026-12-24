package engine

import (
	"context"
	"fmt"
	"strings"

	"github.com/picklr-io/picklr/internal/ir"
)

// RemoteStateType is the data source that reads another configuration's
// state, so its outputs can be referenced.
const RemoteStateType = "picklr_remote_state"

// RemoteStateReader reads the state a backend's settings select, in a
// workspace. The CLI provides one that opens backends relative to the
// configuration's directory.
type RemoteStateReader func(ctx context.Context, settings map[string]string, workspace string) (*ir.State, error)

// readRemoteState reads a picklr_remote_state data source: its outputs
// are the other state's outputs (under "outputs", laid over "defaults"),
// serial, lineage and workspace.
func (e *Engine) readRemoteState(ctx context.Context, res *ir.Resource, resolved map[string]any) (*ir.DataRead, error) {
	addr := resourceAddr(res)
	if e.RemoteState == nil {
		return nil, fmt.Errorf("data source %s: remote state can't be read here", addr)
	}
	settings := map[string]string{}
	if b, ok := resolved["backend"].(map[string]any); ok {
		for k, v := range b {
			if v != nil {
				settings[k] = fmt.Sprint(v)
			}
		}
	}
	workspace, _ := resolved["workspace"].(string)
	if workspace == "" {
		workspace = "default"
	}
	st, err := e.RemoteState(ctx, settings, workspace)
	if err != nil {
		return nil, fmt.Errorf("reading data source %s: %w", addr, err)
	}
	outputs := map[string]any{}
	if d, ok := resolved["defaults"].(map[string]any); ok {
		for k, v := range d {
			outputs[k] = v
		}
	}
	for k, v := range st.Outputs {
		outputs[k] = normalizeValue(v)
	}
	read := *res
	read.Properties = resolved
	for _, name := range st.SensitiveOutputs {
		path := "outputs." + name
		if strings.ContainsAny(name, ".[]\"") {
			path = fmt.Sprintf("outputs[%q]", name)
		}
		read.SensitiveProperties = append(read.SensitiveProperties, path)
	}
	return &ir.DataRead{Address: addr, Resource: &read, Outputs: map[string]any{
		"outputs":   outputs,
		"serial":    st.Serial,
		"lineage":   st.Lineage,
		"workspace": workspace,
	}}, nil
}
