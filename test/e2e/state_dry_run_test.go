package e2e

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestStateDryRun checks state mv/rm --dry-run and state rm with several
// addresses and patterns.
func TestStateDryRun(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	writeConfig(t, dir, `amends "picklr:/Config.pkl"
import "picklr:/null/Resource.pkl" as Null

resources {
  new Null.Resource { name = "web-1" }
  new Null.Resource { name = "web-2" }
  new Null.Resource { name = "api" }
  new Null.Resource { name = "db" }
}
data { new Null.Data { name = "lookup"; values { ["v"] = "1" } } }
`)
	mustRun(t, dir, "apply", "--auto-approve")
	before := mustRun(t, dir, "state", "pull")

	out := mustRun(t, dir, "state", "mv", "null_resource.api", "null_resource.backend", "--dry-run")
	assert.Contains(t, out, "Would move null_resource.api to null_resource.backend")
	out = mustRun(t, dir, "state", "rm", "null_resource.web-*", "null_data.lookup", "--dry-run")
	assert.Contains(t, out, "Would remove null_resource.web-1 from state")
	assert.Contains(t, out, "Would remove null_resource.web-2 from state")
	assert.Contains(t, out, "Would remove data source null_data.lookup from state")
	assert.Contains(t, out, "Dry run: state not changed.")
	assert.Equal(t, before, mustRun(t, dir, "state", "pull"), "dry runs change nothing, serial included")

	// All or nothing: one unknown address removes nothing.
	out, err := run(t, dir, "state", "rm", "null_resource.web-1", "null_resource.nope")
	require.Error(t, err)
	assert.Contains(t, out, "null_resource.nope not found in state")
	assert.Equal(t, before, mustRun(t, dir, "state", "pull"))

	out = mustRun(t, dir, "state", "rm", "null_resource.web-*", "null_resource.db")
	assert.Contains(t, out, "Removed null_resource.web-1 from state (resource was NOT destroyed)")
	assert.Contains(t, out, "Removed null_resource.db from state")
	list := mustRun(t, dir, "state", "list")
	assert.Contains(t, list, "null_resource.api")
	assert.NotContains(t, list, "web-")
	assert.NotContains(t, list, "null_resource.db")
	assert.Contains(t, list, "null_data.lookup")
}
