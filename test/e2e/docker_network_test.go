package e2e

import (
	"fmt"
	"os/exec"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const networkIPAMConfig = `amends "picklr:/Config.pkl"

docker {
  networks {
    ["picklr-e2e-ipam"] {
      ipam {
        new { subnet = "%s"; gateway = "%s"; ipRange = "%s" }
      }
    }
  }
}
`

// TestDockerNetworkIPAM checks that a network gets the configured subnet,
// gateway and range, that a refreshed re-plan is clean, and that a gateway
// outside the subnet is refused.
func TestDockerNetworkIPAM(t *testing.T) {
	if !dockerAvailable() {
		t.Skip("no Docker daemon available")
	}
	cleanup := func() { _ = exec.Command("docker", "network", "rm", "picklr-e2e-ipam").Run() }
	cleanup()
	t.Cleanup(cleanup)

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(networkIPAMConfig, "10.231.0.0/16", "10.231.0.1", "10.231.5.0/24"))
	out, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	got, ok := dockerInspect(t, "network", "picklr-e2e-ipam",
		"{{range .IPAM.Config}}{{.Subnet}} {{.Gateway}} {{.IPRange}}{{end}}")
	require.True(t, ok)
	assert.Equal(t, "10.231.0.0/16 10.231.0.1 10.231.5.0/24", got)

	out, err = run(t, dir, "plan", "--refresh")
	require.NoError(t, err, out)
	assert.Contains(t, out, "No changes")

	writeConfig(t, dir, fmt.Sprintf(networkIPAMConfig, "10.231.0.0/16", "10.99.0.1", "10.231.5.0/24"))
	out, err = run(t, dir, "apply", "--auto-approve")
	require.Error(t, err, out)
	assert.Contains(t, out, "outside subnet")
}
