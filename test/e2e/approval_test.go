package e2e

import (
	"bytes"
	"fmt"
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// runInput runs picklr with input on stdin.
func runInput(t *testing.T, dir, input string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command(picklrBin, append([]string{"--no-color"}, args...)...)
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(input)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	return out.String(), err
}

// TestApprovalRules checks that a declined prompt exits non-zero, that
// --json can't skip approval, and that "yes" on stdin still works.
func TestApprovalRules(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	writeConfig(t, dir, fmt.Sprintf(nullConfig, "1"))

	out, err := runInput(t, dir, "n\n", "apply")
	require.Error(t, err)
	assert.Contains(t, out, "apply cancelled")
	assert.Contains(t, mustRun(t, dir, "state", "list"), "No resources in state.")

	out, err = run(t, dir, "apply", "--json")
	require.Error(t, err)
	assert.Contains(t, out, "apply --json needs --auto-approve")
	assert.Contains(t, mustRun(t, dir, "state", "list"), "No resources in state.")

	out, err = runInput(t, dir, "yes\n", "apply")
	require.NoError(t, err, out)
	assert.NotContains(t, mustRun(t, dir, "state", "list"), "No resources in state.")

	out, err = run(t, dir, "destroy", "--json")
	require.Error(t, err)
	assert.Contains(t, out, "destroy --json needs --auto-approve")

	out, err = runInput(t, dir, "no\n", "destroy")
	require.Error(t, err)
	assert.Contains(t, out, "destroy cancelled")

	out, err = run(t, dir, "destroy")
	require.Error(t, err)
	assert.Contains(t, out, "--auto-approve")
	assert.NotContains(t, mustRun(t, dir, "state", "list"), "No resources in state.")

	mustRun(t, dir, "destroy", "--json", "--auto-approve")
	assert.Contains(t, mustRun(t, dir, "state", "list"), "No resources in state.")
}
