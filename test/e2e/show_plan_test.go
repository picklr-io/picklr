package e2e

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestShowPlanFile renders a saved plan for review before apply.
func TestShowPlanFile(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	writeConfig(t, dir, `amends "picklr:/Config.pkl"
import "picklr:/null/Resource.pkl" as Null

resources {
  new Null.Resource {
    name = "app"
    triggers { ["password"] = "hunter2"; ["v"] = "1" }
    sensitiveProperties { "triggers" }
  }
}
outputs { ["v"] = "1" }
`)
	planFile := filepath.Join(dir, "plan.json")
	mustRun(t, dir, "plan", "-o", planFile)

	out := mustRun(t, dir, "show", planFile)
	assert.Contains(t, out, "Saved plan: created")
	assert.Contains(t, out, "null_resource.app will be created")
	assert.Contains(t, out, "+ v = \"1\"")
	assert.Contains(t, out, "Create:  1")
	assert.NotContains(t, out, "hunter2")

	out = mustRun(t, dir, "show", planFile, "--json")
	assert.Contains(t, out, `"action": "CREATE"`)
	assert.NotContains(t, out, "hunter2")

	// The file itself keeps real values, so apply can use it.
	data, err := os.ReadFile(planFile)
	require.NoError(t, err)
	assert.Contains(t, string(data), "hunter2")

	require.NoError(t, os.WriteFile(filepath.Join(dir, "junk.json"), []byte(`{"a":1}`), 0o644))
	out, err = run(t, dir, "show", filepath.Join(dir, "junk.json"))
	require.Error(t, err)
	assert.Contains(t, out, "is not a saved plan")
}
