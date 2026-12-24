package e2e

import (
	"testing"

	"github.com/stretchr/testify/assert"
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
	mustRun(t, dir, "import", "null_resource.db", "existing-db")
	out := mustRun(t, dir, "state", "show", "null_resource.db")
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
