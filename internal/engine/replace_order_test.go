package engine

import (
	"context"
	"sync"
	"testing"

	"github.com/picklr-io/picklr/internal/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestApply_DependentReplacementsDestroyFirst checks that when a resource
// and its dependents are all replaced, the dependents are destroyed before
// it, and everything is destroyed before anything is recreated.
func TestApply_DependentReplacementsDestroyFirst(t *testing.T) {
	reg := provider.NewRegistry()
	require.NoError(t, reg.LoadProvider("null"))
	eng := NewEngine(reg)
	ctx := context.Background()

	cfg, state := chain()
	for _, r := range state.Resources {
		switch r.Name {
		case "b":
			r.Dependencies = []string{"null_resource.a"}
		case "c":
			r.Dependencies = []string{"null_resource.b"}
		}
	}
	cfg.Resources[0].Properties["triggers"] = map[string]any{"v": "2"}
	plan, err := eng.CreatePlan(ctx, cfg, state)
	require.NoError(t, err)
	require.Len(t, plan.Changes, 3)

	var mu sync.Mutex
	var events []string
	newState, err := eng.ApplyPlanWithCallback(ctx, plan, state, func(e ApplyEvent) {
		if e.Status == "started" {
			mu.Lock()
			events = append(events, e.Action+" "+e.Address)
			mu.Unlock()
		}
	})
	require.NoError(t, err)
	assert.Equal(t, []string{
		"DELETE null_resource.c", "DELETE null_resource.b", "DELETE null_resource.a",
		"CREATE null_resource.a", "CREATE null_resource.b", "CREATE null_resource.c",
	}, events)
	assert.Len(t, newState.Resources, 4)
	for _, c := range plan.Changes {
		assert.Equal(t, "REPLACE", c.Action, "the plan is left alone")
	}

	// b's new trigger resolved to a's new ID.
	for _, r := range newState.Resources {
		if r.Name == "b" {
			assert.Equal(t, "ptr://null_resource/a/id", r.Inputs["triggers"].(map[string]any)["a"])
		}
	}

	// A replacement nothing else being replaced depends on stays one step.
	cfg, state = chain()
	cfg.Resources[3].Properties["triggers"] = map[string]any{"v": "2"}
	plan, err = eng.CreatePlan(ctx, cfg, state)
	require.NoError(t, err)
	events = nil
	_, err = eng.ApplyPlanWithCallback(ctx, plan, state, func(e ApplyEvent) {
		if e.Status == "started" {
			events = append(events, e.Action+" "+e.Address)
		}
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"REPLACE null_resource.other"}, events)
}
