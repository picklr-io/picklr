package e2e

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestStateRmDataSource removes a data source from state, refuses to taint
// one, and checks state edits make saved plans stale.
func TestStateRmDataSource(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	writeConfig(t, dir, `amends "picklr:/Config.pkl"
import "picklr:/null/Resource.pkl" as Null

resources { new Null.Resource { name = "app" } }
data { new Null.Data { name = "settings"; values { ["k"] = "v" } } }
`)
	mustRun(t, dir, "apply", "--auto-approve")

	out, err := run(t, dir, "taint", "null_data.settings")
	require.Error(t, err)
	assert.Contains(t, out, "is a data source, which can't be tainted")

	planFile := filepath.Join(dir, "plan.json")
	mustRun(t, dir, "plan", "-o", planFile)

	out = mustRun(t, dir, "state", "rm", "null_data.settings")
	assert.Contains(t, out, "Removed data source null_data.settings from state")
	out = mustRun(t, dir, "state", "list")
	assert.NotContains(t, out, "null_data.settings")
	assert.Contains(t, out, "null_resource.app")

	// The plan was made before the edit: it is stale now.
	out, err = run(t, dir, "apply", planFile)
	require.Error(t, err)
	assert.Contains(t, out, "saved plan is stale")

	// The next plan reads it again.
	assert.Contains(t, mustRun(t, dir, "plan", "--json"), `"address": "null_data.settings"`)

	for _, args := range [][]string{
		{"taint", "null_resource.app"},
		{"untaint", "null_resource.app"},
		{"state", "mv", "null_resource.app", "null_resource.web"},
		{"state", "rm", "null_resource.web"},
	} {
		mustRun(t, dir, "plan", "-o", planFile)
		mustRun(t, dir, args...)
		out, err = run(t, dir, "apply", planFile)
		require.Error(t, err, "%v should make the saved plan stale", args)
		assert.Contains(t, out, "saved plan is stale")
	}

	_, err = run(t, dir, "state", "rm", "null_data.missing")
	require.Error(t, err)
}
