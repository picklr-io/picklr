package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const containerMountsConfig = `amends "picklr:/Config.pkl"

docker {
  volumes {
    ["picklr-e2e-mountvol"] {}
  }
  containers {
    ["picklr-e2e-mounts"] {
      image = "alpine:3.20"
      command { "sleep"; "300" }
      mounts {
        new { type = "bind"; source = "./data"; target = "/data"; readOnly = true }
        new { type = "volume"; source = "picklr-e2e-mountvol"; target = "/vol" }
        new { type = "tmpfs"; target = "/cache"; tmpfsSize = 2.mib }
      }
      dependsOn { "docker_volume.picklr-e2e-mountvol" }
    }
  }
}
`

// TestContainerMounts checks a read-only relative bind, a named volume and a
// sized tmpfs mount, and that a refreshed plan is clean.
func TestContainerMounts(t *testing.T) {
	requireAlpine(t)
	cleanup := func() {
		_ = exec.Command("docker", "rm", "-f", "picklr-e2e-mounts").Run()
		_ = exec.Command("docker", "volume", "rm", "picklr-e2e-mountvol").Run()
	}
	cleanup()
	t.Cleanup(cleanup)

	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "data"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "data", "hello.txt"), []byte("picklr-bind"), 0o644))
	writeConfig(t, dir, containerMountsConfig)
	out, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)

	got, err := exec.Command("docker", "exec", "picklr-e2e-mounts", "cat", "/data/hello.txt").CombinedOutput()
	require.NoError(t, err, string(got))
	assert.Equal(t, "picklr-bind", string(got))
	assert.Error(t, exec.Command("docker", "exec", "picklr-e2e-mounts", "touch", "/data/x").Run(), "the bind is read-only")
	assert.NoError(t, exec.Command("docker", "exec", "picklr-e2e-mounts", "touch", "/vol/x").Run())
	df, err := exec.Command("docker", "exec", "picklr-e2e-mounts", "sh", "-c", "grep ' /cache ' /proc/mounts").CombinedOutput()
	require.NoError(t, err, string(df))
	assert.Contains(t, string(df), "tmpfs")
	assert.Contains(t, string(df), "size=2048k")

	out, err = run(t, dir, "plan", "--refresh")
	require.NoError(t, err, out)
	assert.Contains(t, out, "No changes")
}
