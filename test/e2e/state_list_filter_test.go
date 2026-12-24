package e2e

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestStateListFilter checks state list filtering by address, type,
// pattern and id.
func TestStateListFilter(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	writeConfig(t, dir, `amends "picklr:/Config.pkl"
import "picklr:/null/Resource.pkl" as Null

resources {
  new Null.Resource { name = "web-1" }
  new Null.Resource { name = "web-2" }
  new Null.Resource { name = "api" }
}
data { new Null.Data { name = "lookup"; values { ["v"] = "1" } } }
`)
	mustRun(t, dir, "apply", "--auto-approve")

	out := mustRun(t, dir, "state", "list", "null_resource.web-*")
	assert.Contains(t, out, "null_resource.web-1")
	assert.Contains(t, out, "null_resource.web-2")
	assert.NotContains(t, out, "null_resource.api")
	assert.Contains(t, out, "Total: 2 resource(s)")

	out = mustRun(t, dir, "state", "list", "null_resource.api", "null_data")
	assert.Contains(t, out, "null_resource.api")
	assert.Contains(t, out, "null_data.lookup (data source")
	assert.NotContains(t, out, "web-1")

	out = mustRun(t, dir, "state", "list", "null_resource")
	assert.Contains(t, out, "Total: 3 resource(s)")
	assert.NotContains(t, out, "null_data")

	assert.Contains(t, mustRun(t, dir, "state", "list", "nothing.*"), "No resources in state match.")

	// --id finds the resource whose id output matches.
	var all []struct {
		Address string `json:"address"`
	}
	require.NoError(t, json.Unmarshal([]byte(mustRun(t, dir, "state", "list", "null_resource.api", "--json")), &all))
	require.Len(t, all, 1)
	assert.Equal(t, "null_resource.api", all[0].Address)
	var show map[string]any
	require.NoError(t, json.Unmarshal([]byte(mustRun(t, dir, "state", "show", "null_resource.web-2", "--json")), &show))
	outputs, _ := show["outputs"].(map[string]any)
	id, _ := outputs["id"].(string)
	require.NotEmpty(t, id, "%v", show)
	out = mustRun(t, dir, "state", "list", "--id", id)
	assert.Contains(t, out, "null_resource.web-2")
	assert.Contains(t, out, "Total: 1 resource(s)")
}
