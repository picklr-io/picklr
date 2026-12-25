package e2e

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const containerTmpfsDNSConfig = `amends "picklr:/Config.pkl"

docker {
  containers {
    ["picklr-e2e-tmpfs"] {
      image = "alpine:3.20"
      command { "sleep"; "300" }
      tmpfs { ["/cache"] = "size=8m"; ["/scratch"] = "" }
      dnsOptions { "ndots:2"; "timeout:3" }
      utsMode = "host"
    }
  }
}
`

// TestContainerTmpfsDNSOptions checks tmpfs mounts, resolv.conf options and
// the host UTS namespace, and that a refreshed plan is clean.
func TestContainerTmpfsDNSOptions(t *testing.T) {
	requireAlpine(t)
	cleanup := func() { _ = exec.Command("docker", "rm", "-f", "picklr-e2e-tmpfs").Run() }
	cleanup()
	t.Cleanup(cleanup)

	dir := t.TempDir()
	writeConfig(t, dir, containerTmpfsDNSConfig)
	out, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)

	got, ok := dockerInspect(t, "container", "picklr-e2e-tmpfs", "{{.HostConfig.UTSMode}} {{index .HostConfig.Tmpfs \"/cache\"}}")
	require.True(t, ok)
	assert.Equal(t, "host size=8m", strings.TrimSpace(got))

	mounts, err := exec.Command("docker", "exec", "picklr-e2e-tmpfs", "cat", "/proc/mounts").Output()
	require.NoError(t, err)
	assert.Contains(t, string(mounts), "tmpfs /cache tmpfs")
	assert.Contains(t, string(mounts), "tmpfs /scratch tmpfs")

	resolv, err := exec.Command("docker", "exec", "picklr-e2e-tmpfs", "cat", "/etc/resolv.conf").Output()
	require.NoError(t, err)
	assert.Contains(t, string(resolv), "ndots:2")
	assert.Contains(t, string(resolv), "timeout:3")

	host, err := exec.Command("hostname").Output()
	require.NoError(t, err)
	name, err := exec.Command("docker", "exec", "picklr-e2e-tmpfs", "hostname").Output()
	require.NoError(t, err)
	assert.Equal(t, strings.TrimSpace(string(host)), strings.TrimSpace(string(name)), "the host's UTS namespace")

	out, err = run(t, dir, "plan", "--refresh")
	require.NoError(t, err, out)
	assert.Contains(t, out, "No changes")

	writeConfig(t, dir, strings.Replace(containerTmpfsDNSConfig, `"size=8m"`, `"size=16m"`, 1))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "will be replaced")
}
