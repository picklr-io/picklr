package e2e

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestExternalPropsEverywhere checks that every command that loads the
// configuration takes -D and --prop-file.
func TestExternalPropsEverywhere(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	writeConfig(t, dir, `amends "picklr:/Config.pkl"

import "picklr:/null/Resource.pkl" as Null

resources { new Null.Resource { name = read("prop:env") } }
outputs { ["env"] = read("prop:env") }
`)
	propFile := filepath.Join(dir, "prod.props")
	require.NoError(t, os.WriteFile(propFile, []byte("# production\nenv = prod\n"), 0o644))
	jsonFile := filepath.Join(dir, "staging.json")
	require.NoError(t, os.WriteFile(jsonFile, []byte(`{"env": "staging"}`), 0o644))

	// Without the property, evaluation fails.
	out, err := run(t, dir, "validate")
	require.Error(t, err)
	assert.Contains(t, out, "prop:env")

	mustRun(t, dir, "validate", "-D", "env=prod")
	mustRun(t, dir, "validate", "--prop-file", propFile)
	assert.Contains(t, mustRun(t, dir, "graph", "--prop-file", propFile), "null_resource.prod")

	out = mustRun(t, dir, "apply", "--auto-approve", "--prop-file", propFile)
	assert.Contains(t, out, "null_resource.prod")
	assert.Equal(t, "prod\n", mustRun(t, dir, "output", "env"))

	// -D wins over files, and later files over earlier ones.
	out = mustRun(t, dir, "plan", "--prop-file", propFile, "--prop-file", jsonFile)
	assert.Contains(t, out, "null_resource.staging")
	out = mustRun(t, dir, "plan", "--prop-file", jsonFile, "-D", "env=prod")
	assert.Contains(t, out, "No changes")

	// Commands that evaluate main.pkl for its backend take them too.
	assert.Contains(t, mustRun(t, dir, "state", "list", "-D", "env=prod"), "null_resource.prod")
	mustRun(t, dir, "destroy", "--auto-approve", "--prop-file", propFile)
	assert.NotContains(t, mustRun(t, dir, "state", "list", "-D", "env=prod"), "null_resource.prod")

	out, err = run(t, dir, "plan", "--prop-file", filepath.Join(dir, "missing.props"))
	require.Error(t, err)
	assert.Contains(t, out, "reading --prop-file")
}

// TestPropsFromEnvironment checks PICKLR_PROP_<key> variables reach the
// configuration, below -D.
func TestPropsFromEnvironment(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	writeConfig(t, dir, `amends "picklr:/Config.pkl"
import "picklr:/null/Resource.pkl" as Null

resources { new Null.Resource { name = read("prop:env") } }
`)
	out, err := runEnv(t, dir, []string{"PICKLR_PROP_env=from-env"}, "plan")
	require.NoError(t, err, out)
	assert.Contains(t, out, "null_resource.from-env will be created")
	out, err = runEnv(t, dir, []string{"PICKLR_PROP_env=from-env"}, "plan", "-D", "env=from-flag")
	require.NoError(t, err, out)
	assert.Contains(t, out, "null_resource.from-flag will be created")
}
