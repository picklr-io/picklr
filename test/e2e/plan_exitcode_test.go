package e2e

import (
	"errors"
	"os/exec"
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
