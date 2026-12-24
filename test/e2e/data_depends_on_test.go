package e2e

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestDataSourceDependsOn checks that a data source with dependsOn on a
// resource that has changes is read during apply, after that change.
func TestDataSourceDependsOn(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	cfg := `amends "picklr:/Config.pkl"
import "picklr:/null/Resource.pkl" as Null

local seed = new Null.Resource { name = "seed"; triggers { ["v"] = "%s" } }
local after = new Null.Data { name = "after"; dependsOn { "null_resource.seed" }; values { ["v"] = "%s" } }
resources { seed }
data { after }
outputs { ["v"] = after.output("v") }
`
	writeConfig(t, dir, fmt.Sprintf(cfg, "1", "1"))
	out := mustRun(t, dir, "plan")
	assert.Contains(t, out, `null_data.after will be read during apply`)
	assert.Contains(t, out, "  Read:    1\n")
	var plan struct {
		Summary map[string]int `json:"summary"`
	}
	require.NoError(t, json.Unmarshal([]byte(mustRun(t, dir, "plan", "--json")), &plan))
	assert.Equal(t, 1, plan.Summary["read"])
	assert.Equal(t, 1, plan.Summary["create"])
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "Data sources read: 1.")
	out = mustRun(t, dir, "output", "v")
	assert.Contains(t, out, "1")

	// Nothing changes: read at plan time, so there's nothing to do.
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")
	assert.NotContains(t, out, "Read:")

	// The resource is replaced: the read waits for it again.
	writeConfig(t, dir, fmt.Sprintf(cfg, "2", "2"))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "null_resource.seed will be replaced")
	assert.Contains(t, out, `null_data.after will be read during apply`)
	assert.Contains(t, out, `~ v = "1" -> (known after apply)`)
	out = mustRun(t, dir, "apply", "--auto-approve", "--json")
	var result struct {
		Summary map[string]int `json:"summary"`
	}
	require.NoError(t, json.Unmarshal([]byte(out), &result), out)
	assert.Equal(t, 1, result.Summary["read"])
	out = mustRun(t, dir, "output", "v")
	assert.Contains(t, out, "2")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")
}
