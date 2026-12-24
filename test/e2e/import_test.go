package e2e

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestImport_Null imports a configured resource: it records the configured
// settings, so the next plan has nothing to change, and the resource's
// dependent can reference it.
func TestImport_Null(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	writeConfig(t, dir, `amends "picklr:/Config.pkl"
import "picklr:/null/Resource.pkl" as Null

resources {
  new Null.Resource { name = "db"; triggers { ["v"] = "1" } }
  new Null.Resource { name = "app"; triggers { ["db"] = "ptr://null_resource/db/id" } }
}
`)
	// --dry-run shows what would be recorded and leaves state alone.
	out := mustRun(t, dir, "import", "--dry-run", "null_resource.db", "existing-db")
	assert.Contains(t, out, "Would record:")
	assert.Contains(t, out, `id = "existing-db"`)
	assert.Contains(t, out, "Dry run: state not changed.")
	assert.Contains(t, mustRun(t, dir, "state", "list"), "No resources in state.")

	mustRun(t, dir, "import", "null_resource.db", "existing-db")
	out = mustRun(t, dir, "state", "show", "null_resource.db")
	assert.Contains(t, out, `id = "existing-db"`)
	assert.Contains(t, out, `triggers = {"v":"1"}`)

	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "null_resource.app will be created")
	assert.NotContains(t, out, "null_resource.db will be")
	mustRun(t, dir, "apply", "--auto-approve")
	out = mustRun(t, dir, "state", "show", "null_resource.app")
	assert.Contains(t, out, "existing-db", "the reference resolves to the imported ID")
	out, err := run(t, dir, "import", "null_resource.db", "again")
	assert.Error(t, err)
	assert.Contains(t, out, "already exists in state")
}

// TestImportEntries imports a resource through an imports entry: the plan
// imports it instead of creating it, apply records it (also from a saved
// plan), and the entry is then a no-op.
func TestImportEntries(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	cfg := `amends "picklr:/Config.pkl"
import "picklr:/null/Resource.pkl" as Null

resources {
  new Null.Resource { name = "db"; triggers { ["v"] = "1" } }
  new Null.Resource { name = "app"; triggers { ["db"] = "ptr://null_resource/db/id" } }
}
imports { new { to = "%s"; id = "existing-db" } }
`
	writeConfig(t, dir, fmt.Sprintf(cfg, "null_resource.db"))
	out := mustRun(t, dir, "plan")
	assert.Contains(t, out, "# null_resource.db will be imported (id: existing-db)")
	assert.Contains(t, out, "Import:  1")
	assert.Contains(t, out, "null_resource.app will be created")
	assert.NotContains(t, out, "null_resource.db will be created")
	_, code := exitCode(t, dir, "plan", "--detailed-exitcode")
	assert.Equal(t, 2, code)
	out = mustRun(t, dir, "plan", "--json")
	assert.Contains(t, out, `"imports"`)

	mustRun(t, dir, "plan", "-o", "saved.json")
	out = mustRun(t, dir, "apply", "--auto-approve", "saved.json")
	assert.Contains(t, out, "null_resource.db: Import complete")
	out = mustRun(t, dir, "state", "show", "null_resource.app")
	assert.Contains(t, out, "existing-db", "the dependent references the imported ID")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes", "the entry is a no-op once imported")

	writeConfig(t, dir, fmt.Sprintf(cfg, "null_resource.nope"))
	out, err := run(t, dir, "plan")
	require.Error(t, err)
	assert.Contains(t, out, "import null_resource.nope, which isn't in the configuration")
}
