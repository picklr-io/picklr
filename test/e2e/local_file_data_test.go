package e2e

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestLocalFileData reads a file while planning, so a change to it shows
// in the next plan.
func TestLocalFileData(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "schema.sql"), []byte("create table a;\n"), 0o644))
	writeConfig(t, dir, `amends "picklr:/Config.pkl"
import "picklr:/local/Data.pkl"
import "picklr:/null/Resource.pkl" as Null

local schema = new Data.File { name = "schema"; path = "schema.sql" }
data { schema }
resources {
  new Null.Resource { name = "db"; triggers { ["schema"] = schema.output("sha256") } }
}
outputs { ["size"] = schema.output("size") }
`)
	out, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	out = mustRun(t, dir, "output", "size", "--raw")
	assert.Equal(t, "16", out[:2])
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes", out)

	require.NoError(t, os.WriteFile(filepath.Join(dir, "schema.sql"), []byte("create table b;\n"), 0o644))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "null_resource.db will be replaced", out)

	require.NoError(t, os.Remove(filepath.Join(dir, "schema.sql")))
	out, err = run(t, dir, "plan")
	require.Error(t, err, out)
	assert.Contains(t, out, "reading schema.sql", out)
}
