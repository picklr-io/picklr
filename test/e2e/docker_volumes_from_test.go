package e2e

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const containerVolumesFromConfig = `amends "picklr:/Config.pkl"

docker {
  containers {
    ["picklr-e2e-vf-data"] {
      image = "alpine:3.20"
      command { "sh"; "-c"; "echo shared > /data/file && sleep 300" }
      volumes { "picklr-e2e-vf-vol:/data" }
    }
    ["picklr-e2e-vf-reader"] {
      image = "alpine:3.20"
      command { "sleep"; "300" }
      volumesFrom { "picklr-e2e-vf-data:ro" }
      dependsOn { "docker_container.picklr-e2e-vf-data" }
    }
  }
}
`

// TestContainerVolumesFrom checks that a container mounts another's
// volumes read-only, and that a refreshed plan is clean.
func TestContainerVolumesFrom(t *testing.T) {
	requireAlpine(t)
	cleanup := func() {
		_ = exec.Command("docker", "rm", "-f", "picklr-e2e-vf-reader", "picklr-e2e-vf-data").Run()
		_ = exec.Command("docker", "volume", "rm", "-f", "picklr-e2e-vf-vol").Run()
	}
	cleanup()
	t.Cleanup(cleanup)

	dir := t.TempDir()
	writeConfig(t, dir, containerVolumesFromConfig)
	out, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)

	got, ok := dockerInspect(t, "container", "picklr-e2e-vf-reader", "{{.HostConfig.VolumesFrom}}")
	require.True(t, ok)
	assert.Equal(t, "[picklr-e2e-vf-data:ro]", strings.TrimSpace(got))

	var data []byte
	require.Eventually(t, func() bool {
		data, err = exec.Command("docker", "exec", "picklr-e2e-vf-reader", "cat", "/data/file").Output()
		return err == nil
	}, 10e9, 2e8)
	assert.Equal(t, "shared", strings.TrimSpace(string(data)))
	err = exec.Command("docker", "exec", "picklr-e2e-vf-reader", "touch", "/data/other").Run()
	assert.Error(t, err, "the volume is mounted read-only")

	out, err = run(t, dir, "plan", "--refresh")
	require.NoError(t, err, out)
	assert.Contains(t, out, "No changes")

	writeConfig(t, dir, strings.Replace(containerVolumesFromConfig, `"picklr-e2e-vf-data:ro"`, `"picklr-e2e-vf-data"`, 1))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "will be replaced")
}
