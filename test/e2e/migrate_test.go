package e2e

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// tfState is a Terraform state with one null_resource, db.
const tfState = `{"version":4,"terraform_version":"1.9.0","serial":3,"lineage":"tf-lineage","outputs":{"greeting":{"value":"hi","type":"string"}},"resources":[
{"mode":"managed","type":"null_resource","name":"db","provider":"provider[\"registry.terraform.io/hashicorp/null\"]","instances":[{"schema_version":0,"attributes":{"id":"123","triggers":{"version":"1"}}}]}
]}`

func writeTFState(t *testing.T, path string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte(tfState), 0o644))
}

// Migration writes the current workspace's state, refuses to replace a
// state holding resources without --force, and reads --state-file.
func TestMigrateFromTerraform_State(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	writeTFState(t, filepath.Join(dir, "tf", "terraform.tfstate"))

	mustRun(t, dir, "workspace", "new", "dev")
	out := mustRun(t, dir, "migrate-from-terraform", "tf")
	assert.Contains(t, out, `workspace "dev"`)

	out = mustRun(t, dir, "state", "list")
	assert.Contains(t, out, "null_resource.db")
	mustRun(t, dir, "workspace", "select", "default")
	out = mustRun(t, dir, "state", "list")
	assert.NotContains(t, out, "null_resource.db", "the default workspace is untouched")

	// dev now holds a resource: a second migration there is refused.
	mustRun(t, dir, "workspace", "select", "dev")
	out, err := run(t, dir, "migrate-from-terraform", "tf")
	require.Error(t, err)
	assert.Contains(t, out, "already holds 1 resource")
	assert.Contains(t, out, "--force")

	// --force replaces it, with a serial above the one replaced.
	before := mustRun(t, dir, "state", "list")
	assert.Contains(t, before, "serial: 3")
	mustRun(t, dir, "migrate-from-terraform", "--force", "--state-file", filepath.Join("tf", "terraform.tfstate"))
	after := mustRun(t, dir, "state", "list")
	assert.Contains(t, after, "serial: 4")
	assert.Contains(t, after, "null_resource.db")

	// A missing state file names the path it tried.
	out, err = run(t, dir, "migrate-from-terraform", "--force", "--state-file", "nope.tfstate")
	require.Error(t, err)
	assert.Contains(t, out, "nope.tfstate")
}
