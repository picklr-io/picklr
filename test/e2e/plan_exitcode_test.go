package e2e

import (
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// exitCode runs picklr and returns its output and exit status.
func exitCode(t *testing.T, dir string, args ...string) (string, int) {
	t.Helper()
	out, err := run(t, dir, args...)
	if err == nil {
		return out, 0
	}
	var exit *exec.ExitError
	require.True(t, errors.As(err, &exit), "picklr %s: %v", strings.Join(args, " "), err)
	return out, exit.ExitCode()
}

// TestPlanDetailedExitCode checks plan --detailed-exitcode exits 2 with
// changes, 0 without and 1 on an error, as text and as JSON.
func TestPlanDetailedExitCode(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	writeConfig(t, dir, strings.Replace(nullConfig, "%s", "1", 1))

	out, code := exitCode(t, dir, "plan", "--detailed-exitcode")
	assert.Equal(t, 2, code, out)
	assert.Contains(t, out, "Create:  2")
	assert.NotContains(t, out, "Error", "changes aren't an error")
	_, code = exitCode(t, dir, "plan", "--detailed-exitcode", "--json")
	assert.Equal(t, 2, code)
	_, code = exitCode(t, dir, "plan")
	assert.Equal(t, 0, code, "without the flag changes exit 0")

	mustRun(t, dir, "apply", "--auto-approve")
	out, code = exitCode(t, dir, "plan", "--detailed-exitcode")
	assert.Equal(t, 0, code, out)
	assert.Contains(t, out, "No changes")
	_, code = exitCode(t, dir, "plan", "--detailed-exitcode", "--json")
	assert.Equal(t, 0, code)

	writeConfig(t, dir, "this is not pkl")
	out, code = exitCode(t, dir, "plan", "--detailed-exitcode")
	assert.Equal(t, 1, code, out)
	assert.Contains(t, out, "Error")
}

// TestReplace plans and applies a replacement with --replace, which
// replaces dependents too and leaves state alone until apply.
func TestReplace(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	writeConfig(t, dir, strings.Replace(nullConfig, "%s", "1", 1))
	mustRun(t, dir, "apply", "--auto-approve")

	out := mustRun(t, dir, "plan", "--replace", "null_resource.db")
	assert.Contains(t, out, "null_resource.db will be replaced")
	assert.Contains(t, out, "null_resource.app will be replaced", "app references db's ID")
	assert.Contains(t, out, "Replace: 2")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes", "plan --replace doesn't write state")

	out, err := run(t, dir, "plan", "--replace", "null_resource.nope")
	require.Error(t, err)
	assert.Contains(t, out, "no such resource")

	out = mustRun(t, dir, "apply", "--auto-approve", "--replace", "null_resource.app")
	assert.Contains(t, out, "1 added, 0 changed, 1 destroyed")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")
}

// propsConfig reads its trigger from an external property.
const propsConfig = `amends "picklr:/Config.pkl"
import "picklr:/null/Resource.pkl" as Null

resources {
  new Null.Resource { name = "env"; triggers { ["env"] = read("prop:env") } }
}
`

// TestPlanProps checks plan takes -D like apply, and that a plan saved
// with -o (also with --json) applies with the values it was made with.
func TestPlanProps(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	writeConfig(t, dir, propsConfig)

	out := mustRun(t, dir, "plan", "-D", "env=prod")
	assert.Contains(t, out, `"env":"prod"`)
	_, err := run(t, dir, "plan")
	require.Error(t, err, "the property is required")

	out = mustRun(t, dir, "plan", "--json", "-D", "env=staging", "-o", "saved.json")
	assert.Contains(t, out, "staging")
	assert.FileExists(t, filepath.Join(dir, "saved.json"), "--json honours -o")
	mustRun(t, dir, "apply", "--auto-approve", "saved.json")
	out = mustRun(t, dir, "plan", "-D", "env=staging")
	assert.Contains(t, out, "No changes")
	out = mustRun(t, dir, "plan", "-D", "env=prod")
	assert.Contains(t, out, "null_resource.env will be replaced")
}
