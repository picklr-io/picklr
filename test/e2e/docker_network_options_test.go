package e2e

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const networkOptionsConfig = `amends "picklr:/Config.pkl"

docker {
  networks {
    ["picklr-e2e-net-opts"] {
      attachable = true
      options { ["com.docker.network.driver.mtu"] = "1400" }
    }
  }
}
`

// TestDockerNetworkOptions checks an attachable network with a driver
// option, and that a refreshed plan is clean.
func TestDockerNetworkOptions(t *testing.T) {
	requireAlpine(t)
	cleanup := func() { _ = exec.Command("docker", "network", "rm", "picklr-e2e-net-opts").Run() }
	cleanup()
	t.Cleanup(cleanup)

	dir := t.TempDir()
	writeConfig(t, dir, networkOptionsConfig)
	out, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	got, ok := dockerInspect(t, "network", "picklr-e2e-net-opts", "{{.Attachable}} {{index .Options \"com.docker.network.driver.mtu\"}}")
	require.True(t, ok)
	assert.Equal(t, "true 1400", strings.TrimSpace(got))

	out = mustRun(t, dir, "plan", "--refresh")
	assert.Contains(t, out, "No changes")

	writeConfig(t, dir, strings.Replace(networkOptionsConfig, `"1400"`, `"1300"`, 1))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "will be replaced")
	mustRun(t, dir, "destroy", "--auto-approve")
}
