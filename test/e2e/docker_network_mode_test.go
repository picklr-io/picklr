package e2e

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const containerNetworkModeConfig = `amends "picklr:/Config.pkl"

docker {
  networks {
    ["picklr-e2e-fixed"] {
      ipam { new { subnet = "172.31.240.0/24" } }
    }
  }
  containers {
    ["picklr-e2e-fixed-ip"] {
      image = "alpine:3.20"
      command { "sleep"; "300" }
      networks { "ptr://docker_network/picklr-e2e-fixed/name" }
      ipv4Address = "172.31.240.10"
      macAddress = "02:42:AC:1F:F0:0A"
    }
    ["picklr-e2e-sidecar"] {
      image = "alpine:3.20"
      command { "sleep"; "300" }
      networkMode = "container:picklr-e2e-fixed-ip"
      dependsOn { "docker_container.picklr-e2e-fixed-ip" }
    }
    ["picklr-e2e-offline"] {
      image = "alpine:3.20"
      command { "sleep"; "300" }
      networkMode = "none"
    }
  }
}
`

// TestContainerNetworkMode checks a fixed address and MAC on a network, a
// container sharing another's network stack, one without networking, and
// that a refreshed plan is clean.
func TestContainerNetworkMode(t *testing.T) {
	requireAlpine(t)
	cleanup := func() {
		_ = exec.Command("docker", "rm", "-f", "picklr-e2e-sidecar", "picklr-e2e-fixed-ip", "picklr-e2e-offline").Run()
		_ = exec.Command("docker", "network", "rm", "picklr-e2e-fixed").Run()
	}
	cleanup()
	t.Cleanup(cleanup)

	dir := t.TempDir()
	writeConfig(t, dir, containerNetworkModeConfig)
	out, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)

	got, ok := dockerInspect(t, "container", "picklr-e2e-fixed-ip",
		`{{range .NetworkSettings.Networks}}{{.IPAddress}} {{.MacAddress}}{{end}}`)
	require.True(t, ok)
	assert.Equal(t, "172.31.240.10 02:42:ac:1f:f0:0a", strings.TrimSpace(got))

	addr, err := exec.Command("docker", "exec", "picklr-e2e-sidecar", "ip", "-4", "-o", "addr", "show", "eth0").CombinedOutput()
	require.NoError(t, err, string(addr))
	assert.Contains(t, string(addr), "172.31.240.10", "the sidecar shares the first container's network stack")

	links, err := exec.Command("docker", "exec", "picklr-e2e-offline", "ls", "/sys/class/net").CombinedOutput()
	require.NoError(t, err, string(links))
	assert.Equal(t, "lo", strings.TrimSpace(string(links)), "no networking: only loopback")

	out, err = run(t, dir, "plan", "--refresh")
	require.NoError(t, err, out)
	assert.Contains(t, out, "No changes")

	mustRun(t, dir, "destroy", "--auto-approve")
}
