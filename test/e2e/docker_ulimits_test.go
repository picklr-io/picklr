package e2e

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const containerUlimitsConfig = `amends "picklr:/Config.pkl"

docker {
  containers {
    ["picklr-e2e-ulimits"] {
      image = "alpine:3.20"
      command { "sleep"; "300" }
      ulimits { ["nofile"] { soft = 4096; hard = 8192 } }
      shmSize = 128.mib
    }
  }
}
`

// TestContainerUlimits checks a ulimit and the /dev/shm size, and that a
// refreshed plan is clean.
func TestContainerUlimits(t *testing.T) {
	requireAlpine(t)
	cleanup := func() { _ = exec.Command("docker", "rm", "-f", "picklr-e2e-ulimits").Run() }
	cleanup()
	t.Cleanup(cleanup)

	dir := t.TempDir()
	writeConfig(t, dir, containerUlimitsConfig)
	out, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)

	limits, err := exec.Command("docker", "exec", "picklr-e2e-ulimits", "sh", "-c", "ulimit -Sn; ulimit -Hn").CombinedOutput()
	require.NoError(t, err, string(limits))
	assert.Equal(t, "4096\n8192\n", string(limits))
	shm, err := exec.Command("docker", "exec", "picklr-e2e-ulimits", "sh", "-c", "grep ' /dev/shm ' /proc/mounts").CombinedOutput()
	require.NoError(t, err, string(shm))
	assert.True(t, strings.Contains(string(shm), "size=131072k"), string(shm))

	out, err = run(t, dir, "plan", "--refresh")
	require.NoError(t, err, out)
	assert.Contains(t, out, "No changes")
}
