package e2e

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// runEnv runs picklr in dir with extra environment variables.
func runEnv(t *testing.T, dir string, env []string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command(picklrBin, append([]string{"--no-color"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	return out.String(), err
}

// TestWorkspaceEnv checks that PICKLR_WORKSPACE selects the workspace for
// every command without touching .picklr/workspace.
func TestWorkspaceEnv(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	writeConfig(t, dir, `amends "picklr:/Config.pkl"
import "picklr:/null/Resource.pkl" as Null

resources { new Null.Resource { name = "app" } }
`)
	ci := []string{"PICKLR_WORKSPACE=ci-1"}

	out, err := runEnv(t, dir, ci, "apply", "--auto-approve")
	require.NoError(t, err, out)
	assert.FileExists(t, filepath.Join(dir, ".picklr", "state.ci-1.pkl"))
	out, err = runEnv(t, dir, ci, "state", "list")
	require.NoError(t, err, out)
	assert.Contains(t, out, "null_resource.app")

	// The selected workspace on disk is untouched.
	assert.Equal(t, "default\n", mustRun(t, dir, "workspace", "show"))
	assert.Contains(t, mustRun(t, dir, "state", "list"), "No resources in state.")

	out, err = runEnv(t, dir, ci, "workspace", "show")
	require.NoError(t, err, out)
	assert.Contains(t, out, "ci-1\n")
	assert.Contains(t, out, "(selected by PICKLR_WORKSPACE)")
	out, err = runEnv(t, dir, ci, "workspace", "list")
	require.NoError(t, err, out)
	assert.Contains(t, out, "* ci-1")

	out, err = runEnv(t, dir, ci, "workspace", "select", "default")
	require.Error(t, err)
	assert.Contains(t, out, `PICKLR_WORKSPACE is set (to "ci-1")`)

	out, err = runEnv(t, dir, ci, "workspace", "new", "other")
	require.NoError(t, err, out)
	assert.Contains(t, out, `Created workspace "other" (PICKLR_WORKSPACE=ci-1 still selects the workspace)`)
	assert.Equal(t, "default\n", mustRun(t, dir, "workspace", "show"))

	out, err = runEnv(t, dir, []string{"PICKLR_WORKSPACE=../escape"}, "plan")
	require.Error(t, err)
	assert.Contains(t, out, "PICKLR_WORKSPACE: invalid workspace name")

	out, err = runEnv(t, dir, ci, "destroy", "--auto-approve")
	require.NoError(t, err, out)
}
