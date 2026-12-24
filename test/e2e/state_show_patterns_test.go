package e2e

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestStateShowPatterns shows several resources by address, type and
// pattern, as text and JSON.
func TestStateShowPatterns(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	writeConfig(t, dir, `amends "picklr:/Config.pkl"
import "picklr:/null/Resource.pkl" as Null

resources {
  new Null.Resource { name = "web-1" }
  new Null.Resource { name = "web-2" }
  new Null.Resource { name = "db" }
}
data { new Null.Data { name = "settings"; values { ["k"] = "v" } } }
`)
	mustRun(t, dir, "apply", "--auto-approve")

	// A single exact address keeps printing one object.
	var one map[string]any
	require.NoError(t, json.Unmarshal([]byte(mustRun(t, dir, "state", "show", "--json", "null_resource.db")), &one))
	assert.Equal(t, "null_resource.db", one["address"])

	var many []map[string]any
	out := mustRun(t, dir, "state", "show", "--json", "null_resource.web-*", "null_data.settings")
	require.NoError(t, json.Unmarshal([]byte(out), &many))
	require.Len(t, many, 3)
	assert.Equal(t, "null_resource.web-1", many[0]["address"])
	assert.Equal(t, "null_resource.web-2", many[1]["address"])
	assert.Equal(t, "data", many[2]["mode"])

	// A pattern matching one resource still prints an array.
	out = mustRun(t, dir, "state", "show", "--json", "null_resource.d*")
	require.NoError(t, json.Unmarshal([]byte(out), &many))
	require.Len(t, many, 1)

	out = mustRun(t, dir, "state", "show", "null_resource")
	assert.Contains(t, out, "# null_resource.web-1")
	assert.Contains(t, out, "# null_resource.web-2")
	assert.Contains(t, out, "# null_resource.db")
	assert.NotContains(t, out, "null_data.settings")

	out, err := run(t, dir, "state", "show", "null_resource.db", "null_resource.missing")
	require.Error(t, err)
	assert.Contains(t, out, "resource null_resource.missing not found in state")
}
