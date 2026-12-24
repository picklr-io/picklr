package e2e

import (
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestRefreshOnly reviews changes made outside Picklr before recording them.
func TestRefreshOnly(t *testing.T) {
	if !dockerAvailable() {
		t.Skip("no Docker daemon available")
	}
	cleanup := func() {
		_ = exec.Command("docker", "volume", "rm", "picklr-ro-keep").Run()
		_ = exec.Command("docker", "volume", "rm", "picklr-ro-gone").Run()
	}
	cleanup()
	t.Cleanup(cleanup)

	dir := t.TempDir()
	mustRun(t, dir, "init")
	writeConfig(t, dir, `amends "picklr:/Config.pkl"

docker {
  volumes {
    ["picklr-ro-keep"] {}
    ["picklr-ro-gone"] {}
  }
}
`)
	mustRun(t, dir, "apply", "--auto-approve")

	out := mustRun(t, dir, "plan", "--refresh-only", "--detailed-exitcode")
	assert.Contains(t, out, "No changes. State matches the infrastructure.")

	b, err := exec.Command("docker", "volume", "rm", "picklr-ro-gone").CombinedOutput()
	require.NoError(t, err, string(b))

	// The plan shows the change and records nothing.
	planFile := filepath.Join(dir, "refresh.json")
	out, err = run(t, dir, "plan", "--refresh-only", "--detailed-exitcode", "-o", planFile)
	var exit interface{ ExitCode() int }
	require.ErrorAs(t, err, &exit, out)
	assert.Equal(t, 2, exit.ExitCode())
	assert.Contains(t, out, "docker_volume.picklr-ro-gone: DELETED")
	assert.Contains(t, out, "docker_volume.picklr-ro-keep: OK")
	assert.Contains(t, out, "records the 1 change(s) above in state")
	assert.Contains(t, mustRun(t, dir, "state", "list"), "docker_volume.picklr-ro-gone")

	out = mustRun(t, dir, "show", planFile, "--json")
	assert.Contains(t, out, `"refresh_only": true`)

	// Applying it records the deletion and creates nothing.
	out = mustRun(t, dir, "apply", planFile)
	assert.Contains(t, out, "Refresh recorded: 1 change(s) written to state.")
	out = mustRun(t, dir, "state", "list")
	assert.NotContains(t, out, "picklr-ro-gone")
	assert.Contains(t, out, "docker_volume.picklr-ro-keep")
	_, err = exec.Command("docker", "volume", "inspect", "picklr-ro-gone").CombinedOutput()
	assert.Error(t, err, "refresh-only must not recreate the volume")

	// apply --refresh-only asks first; with no answer nothing is recorded.
	b, err = exec.Command("docker", "volume", "rm", "picklr-ro-keep").CombinedOutput()
	require.NoError(t, err, string(b))
	out, err = run(t, dir, "apply", "--refresh-only")
	require.Error(t, err)
	assert.Contains(t, out, "Record these 1 change(s) in state?")
	assert.Contains(t, out, "--auto-approve")
	assert.Contains(t, mustRun(t, dir, "state", "list"), "docker_volume.picklr-ro-keep")
	out = mustRun(t, dir, "apply", "--refresh-only", "--auto-approve")
	assert.Contains(t, out, "Refresh recorded")
	assert.Contains(t, mustRun(t, dir, "state", "list"), "No resources in state.")

	out, err = run(t, dir, "plan", "--refresh-only", "--target", "docker_volume.picklr-ro-keep")
	assert.Error(t, err)
	assert.Contains(t, out, "matches no resource in state")
}
