package e2e

import (
	"os/exec"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const containerDevicesConfig = `amends "picklr:/Config.pkl"

docker {
  containers {
    ["picklr-e2e-devices"] {
      image = "alpine:3.20"
      command { "sleep"; "300" }
      devices { new { hostPath = "/dev/zero"; containerPath = "/dev/picklr-zero"; permissions = "r" } }
      sysctls { ["net.core.somaxconn"] = "1234" }
    }
  }
}
`

// TestContainerDevicesAndSysctls checks a host device under another path and
// a namespaced sysctl, and that a refreshed plan is clean.
func TestContainerDevicesAndSysctls(t *testing.T) {
	requireAlpine(t)
	cleanup := func() { _ = exec.Command("docker", "rm", "-f", "picklr-e2e-devices").Run() }
	cleanup()
	t.Cleanup(cleanup)

	dir := t.TempDir()
	writeConfig(t, dir, containerDevicesConfig)
	out, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)

	got, err := exec.Command("docker", "exec", "picklr-e2e-devices", "sh", "-c",
		"test -c /dev/picklr-zero && echo device; cat /proc/sys/net/core/somaxconn").CombinedOutput()
	require.NoError(t, err, string(got))
	assert.Equal(t, "device\n1234\n", string(got))

	out, err = run(t, dir, "plan", "--refresh")
	require.NoError(t, err, out)
	assert.Contains(t, out, "No changes")
}
