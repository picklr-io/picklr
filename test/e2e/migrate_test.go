package e2e

import (
	"encoding/json"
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

// tfStateInstances has a configured resource, count and for_each
// instances, and a resource main.pkl doesn't configure.
const tfStateInstances = `{"version":4,"serial":1,"lineage":"tf","resources":[
{"mode":"managed","type":"null_resource","name":"db","provider":"provider[\"registry.terraform.io/hashicorp/null\"]","instances":[{"attributes":{"id":"1"}}]},
{"mode":"managed","type":"null_resource","name":"web","provider":"provider[\"registry.terraform.io/hashicorp/null\"]","instances":[{"index_key":0,"attributes":{"id":"2"}},{"index_key":1,"attributes":{"id":"3"}}]},
{"mode":"managed","type":"null_resource","name":"each","provider":"provider[\"registry.terraform.io/hashicorp/null\"]","instances":[{"index_key":"a","attributes":{"id":"4"}}]},
{"mode":"managed","type":"null_resource","name":"old","provider":"provider[\"registry.terraform.io/hashicorp/null\"]","instances":[{"attributes":{"id":"5"}}]},
{"mode":"data","type":"null_data_source","name":"d","provider":"provider[\"registry.terraform.io/hashicorp/null\"]","instances":[{"attributes":{"id":"6"}}]}
]}`

const migrateInstancesConfig = `amends "picklr:/Config.pkl"
import "picklr:/null/Resource.pkl" as Null

resources {
  new Null.Resource { name = "db"; triggers { ["version"] = "1" } }
  for (i in List(0, 1)) {
    new Null.Resource { name = "web[\(i)]"; dependsOn { "db" }; triggers { ["n"] = "\(i)" } }
  }
  new Null.Resource { name = "each[\"a\"]"; triggers { ["k"] = "a" } }
}
`

// Migrated resources main.pkl configures record its settings and
// dependencies; instances are named web[0] and each["a"] like Terraform
// addresses them; unconfigured ones are named in a warning.
func TestMigrateFromTerraform_Configured(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	writeConfig(t, dir, migrateInstancesConfig)
	writeTFState(t, filepath.Join(dir, "tf", "terraform.tfstate"))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "tf", "terraform.tfstate"), []byte(tfStateInstances), 0o644))

	out := mustRun(t, dir, "migrate-from-terraform", "tf")
	assert.Contains(t, out, "Converted 5 resources")
	assert.Contains(t, out, "doesn't configure 1 migrated resource")
	assert.Contains(t, out, "  null_resource.old\n")

	out = mustRun(t, dir, "state", "list")
	for _, addr := range []string{"null_resource.db", "null_resource.web[0]", "null_resource.web[1]", `null_resource.each["a"]`, "null_resource.old"} {
		assert.Contains(t, out, addr)
	}
	assert.NotContains(t, out, "null_data_source")

	out = mustRun(t, dir, "state", "show", "--json", "null_resource.web[1]")
	assert.Contains(t, out, `"n": "1"`, "configured inputs are recorded")
	assert.Contains(t, out, `"null_resource.db"`, "and its dependencies")
	assert.Contains(t, out, `"id": "3"`, "Terraform's attributes are the outputs")

	// Only the unconfigured resource changes.
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "null_resource.old will be destroyed")
	assert.Contains(t, out, "Delete:  1")
	assert.Contains(t, out, "NoOp:    4")
}

// --dry-run prints what a migration would record without writing state,
// even when no .picklr directory exists yet; --json prints it for scripts.
func TestMigrateFromTerraform_DryRunJSON(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, migrateInstancesConfig)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "terraform.tfstate"), []byte(tfStateInstances), 0o644))

	out := mustRun(t, dir, "migrate-from-terraform", "--dry-run")
	assert.Contains(t, out, `null_resource.web[1] -> null_resource.web[1] (configured)`)
	assert.Contains(t, out, `null_resource.each["a"] -> null_resource.each["a"] (configured)`)
	assert.Contains(t, out, "null_resource.old -> null_resource.old (not configured)")
	assert.Contains(t, out, "state not changed")
	assert.NoDirExists(t, filepath.Join(dir, ".picklr"))

	out = mustRun(t, dir, "migrate-from-terraform", "--dry-run", "--json")
	var result struct {
		DryRun    bool   `json:"dry_run"`
		Workspace string `json:"workspace"`
		Resources []struct {
			Address    string `json:"address"`
			TFAddress  string `json:"terraform_address"`
			Configured bool   `json:"configured"`
		} `json:"resources"`
		Unconfigured []string `json:"unconfigured"`
	}
	require.NoError(t, json.Unmarshal([]byte(out), &result), out)
	assert.True(t, result.DryRun)
	assert.Equal(t, "default", result.Workspace)
	require.Len(t, result.Resources, 5)
	assert.Equal(t, "null_resource.db", result.Resources[0].Address)
	assert.True(t, result.Resources[0].Configured)
	assert.Equal(t, []string{"null_resource.old"}, result.Unconfigured)

	// A real run with --json writes the state and prints the same shape.
	out = mustRun(t, dir, "migrate-from-terraform", "--json")
	require.NoError(t, json.Unmarshal([]byte(out), &result), out)
	assert.False(t, result.DryRun)
	out = mustRun(t, dir, "state", "list")
	assert.Contains(t, out, "null_resource.old")
}
