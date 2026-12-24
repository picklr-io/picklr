package e2e

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestGraphJSON checks the dependency graph as JSON.
func TestGraphJSON(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, `amends "picklr:/Config.pkl"
import "picklr:/null/Resource.pkl" as Null

local base = new Null.Resource { name = "base" }
local lookup = new Null.Data { name = "lookup"; values { ["id"] = base.output("id") } }
resources {
  base
  new Null.Resource { name = "app"; triggers { ["v"] = lookup.output("id") } }
  new Null.Resource { name = "after"; dependsOn { "null_resource.app" } }
  new Null.Resource { name = "watch"; lifecycle { replaceTriggeredBy { "null_resource.base" } } }
}
data { lookup }
`)
	out := mustRun(t, dir, "graph", "--json")
	var g struct {
		Nodes []struct{ Address, Type, Name, Provider, Mode string }
		Edges []struct{ From, To, Kind string }
		Order []string
	}
	require.NoError(t, json.Unmarshal([]byte(out), &g), out)

	modes := map[string]string{}
	for _, n := range g.Nodes {
		modes[n.Address] = n.Mode
		assert.Equal(t, "null", n.Provider)
	}
	assert.Equal(t, map[string]string{
		"null_resource.base": "resource", "null_resource.app": "resource",
		"null_resource.after": "resource", "null_resource.watch": "resource",
		"null_data.lookup": "data",
	}, modes)

	edges := map[string]string{}
	for _, e := range g.Edges {
		edges[e.From+" -> "+e.To] = e.Kind
	}
	assert.Equal(t, map[string]string{
		"null_data.lookup -> null_resource.base":    "reference",
		"null_resource.app -> null_data.lookup":     "reference",
		"null_resource.after -> null_resource.app":  "dependsOn",
		"null_resource.watch -> null_resource.base": "replaceTriggeredBy",
	}, edges)

	pos := map[string]int{}
	for i, a := range g.Order {
		pos[a] = i
	}
	require.Len(t, g.Order, 5)
	assert.Less(t, pos["null_resource.base"], pos["null_data.lookup"])
	assert.Less(t, pos["null_data.lookup"], pos["null_resource.app"])
	assert.Less(t, pos["null_resource.app"], pos["null_resource.after"])

	// DOT is still the default.
	assert.Contains(t, mustRun(t, dir, "graph"), "digraph picklr {")
}
