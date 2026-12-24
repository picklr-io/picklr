package engine

import (
	"context"
	"testing"

	"github.com/picklr-io/picklr/internal/ir"
	"github.com/picklr-io/picklr/internal/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// chain is three null resources, each triggered by the previous one's id.
func chain() (*ir.Config, *ir.State) {
	res := func(name string, triggers map[string]any) *ir.Resource {
		return &ir.Resource{Type: "null_resource", Name: name, Provider: "null", Properties: map[string]any{"triggers": triggers}}
	}
	cfg := &ir.Config{Resources: []*ir.Resource{
		res("a", map[string]any{"v": "1"}),
		res("b", map[string]any{"a": "ptr://null_resource/a/id"}),
		res("c", map[string]any{"b": "ptr://null_resource/b/id"}),
		res("other", map[string]any{"v": "1"}),
	}}
	state := &ir.State{}
	for _, r := range cfg.Resources {
		state.Resources = append(state.Resources, &ir.ResourceState{
			Type: r.Type, Name: r.Name, Provider: "null",
			Inputs:  map[string]any{"triggers": r.Properties["triggers"]},
			Outputs: map[string]any{"id": "null-" + r.Name, "triggers": r.Properties["triggers"]},
		})
	}
	return cfg, state
}

func TestPlan_ReplacedDependencyReplansDependents(t *testing.T) {
	reg := provider.NewRegistry()
	require.NoError(t, reg.LoadProvider("null"))
	eng := NewEngine(reg)

	cfg, state := chain()
	plan, err := eng.CreatePlan(context.Background(), cfg, state)
	require.NoError(t, err)
	assert.Empty(t, plan.Changes, "nothing changed")

	// Replacing a replans b, which references it, and so c in turn.
	cfg, state = chain()
	cfg.Resources[0].Properties["triggers"] = map[string]any{"v": "2"}
	plan, err = eng.CreatePlan(context.Background(), cfg, state)
	require.NoError(t, err)
	actions := map[string]string{}
	for _, c := range plan.Changes {
		actions[c.Address] = c.Action
	}
	assert.Equal(t, map[string]string{
		"null_resource.a": "REPLACE",
		"null_resource.b": "REPLACE",
		"null_resource.c": "REPLACE",
	}, actions)
	assert.Equal(t, 3, plan.Summary.Replace)
	assert.Equal(t, 1, plan.Summary.NoOp)
	for _, c := range plan.Changes[1:] {
		d := c.Diff["triggers"]
		require.NotNil(t, d, c.Address)
		for _, v := range d.After.(map[string]any) {
			assert.Equal(t, KnownAfterApply, v)
		}
		assert.Equal(t, "update", d.Action)
	}
	// The planned config keeps the reference, resolved at apply.
	assert.Equal(t, "ptr://null_resource/a/id", plan.Changes[1].Desired.Properties["triggers"].(map[string]any)["a"])

	// A tainted resource replans its dependents too.
	cfg, state = chain()
	state.Resources[1].Outputs["_tainted"] = true
	plan, err = eng.CreatePlan(context.Background(), cfg, state)
	require.NoError(t, err)
	require.Len(t, plan.Changes, 2)
	assert.Equal(t, "null_resource.b", plan.Changes[0].Address)
	assert.Equal(t, "null_resource.c", plan.Changes[1].Address)
}

func TestMarkKnownAfterApply(t *testing.T) {
	pending := map[string]bool{"aws:EC2.Vpc.main": true}
	props := map[string]any{
		"vpc_id":  "ptr://aws:EC2.Vpc/main/id",
		"subnets": []any{"ptr://aws:EC2.Subnet/a/id", map[string]any{"vpc": "ptr://aws:EC2.Vpc/main/id"}},
		"name":    "web",
	}
	planned, attrs := pendingAttributes(props, pending)
	assert.Equal(t, []string{"subnets", "vpc_id"}, attrs)
	assert.Equal(t, KnownAfterApply, planned["vpc_id"])
	assert.Equal(t, []any{"ptr://aws:EC2.Subnet/a/id", map[string]any{"vpc": KnownAfterApply}}, planned["subnets"])
	assert.Equal(t, "ptr://aws:EC2.Vpc/main/id", props["vpc_id"], "the input is left alone")
}

func TestPlan_Replace(t *testing.T) {
	reg := provider.NewRegistry()
	require.NoError(t, reg.LoadProvider("null"))
	eng := NewEngine(reg)

	addrs := func(p *ir.Plan) []string {
		var out []string
		for _, c := range p.Changes {
			assert.Equal(t, "REPLACE", c.Action, c.Address)
			out = append(out, c.Address)
		}
		return out
	}

	cfg, state := chain()
	eng.Replace = []string{"null_resource.other"}
	plan, err := eng.CreatePlan(context.Background(), cfg, state)
	require.NoError(t, err)
	assert.Equal(t, []string{"null_resource.other"}, addrs(plan))

	// Dependents of a forced replacement are re-planned too.
	cfg, state = chain()
	eng.Replace = []string{"null_resource.a"}
	plan, err = eng.CreatePlan(context.Background(), cfg, state)
	require.NoError(t, err)
	assert.Equal(t, []string{"null_resource.a", "null_resource.b", "null_resource.c"}, addrs(plan))
	for _, r := range state.Resources {
		assert.Nil(t, r.Outputs["_tainted"], "state is left alone")
	}

	cfg, state = chain()
	eng.Replace = []string{"null_resource.missing"}
	_, err = eng.CreatePlan(context.Background(), cfg, state)
	assert.ErrorContains(t, err, "--replace null_resource.missing: no such resource")

	// Patterns select resources from the configuration.
	cfg, state = chain()
	eng.Replace = []string{"null_resource.o*"}
	plan, err = eng.CreatePlan(context.Background(), cfg, state)
	require.NoError(t, err)
	assert.Equal(t, []string{"null_resource.other"}, addrs(plan))

	cfg, state = chain()
	eng.Replace = []string{"null_resource"}
	plan, err = eng.CreatePlan(context.Background(), cfg, state)
	require.NoError(t, err)
	assert.Len(t, plan.Changes, len(cfg.Resources))

	cfg, state = chain()
	eng.Replace = []string{"null_resource.zz*"}
	_, err = eng.CreatePlan(context.Background(), cfg, state)
	assert.ErrorContains(t, err, "--replace null_resource.zz*: no such resource")
	eng.Replace = nil
}
