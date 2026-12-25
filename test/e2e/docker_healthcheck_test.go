package e2e

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const containerHealthcheckConfig = `amends "picklr:/Config.pkl"

docker {
  containers {
    ["picklr-e2e-healthcheck"] {
      image = "alpine:3.20"
      command { "sleep"; "300" }
      healthcheck {
        test { "CMD"; "true" }
        interval = "1m"
        timeout = "5s"
        startPeriod = "10s"
        startInterval = "1s"
        retries = 2
      }
      wait = true
    }
  }
}
`

// TestContainerHealthcheckDrift checks the start interval, that a refreshed
// plan is clean although Docker reports "1m0s" for "1m", and that an
// imported container with another healthcheck is replaced.
func TestContainerHealthcheckDrift(t *testing.T) {
	requireAlpine(t)
	cleanup := func() { _ = exec.Command("docker", "rm", "-f", "picklr-e2e-healthcheck").Run() }
	cleanup()
	t.Cleanup(cleanup)

	dir := t.TempDir()
	writeConfig(t, dir, containerHealthcheckConfig)
	out, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	got, ok := dockerInspect(t, "container", "picklr-e2e-healthcheck", "{{.Config.Healthcheck.Interval}} {{.Config.Healthcheck.StartInterval}} {{.Config.Healthcheck.Retries}}")
	require.True(t, ok)
	assert.Equal(t, "1m0s 1s 2", strings.TrimSpace(got))

	out = mustRun(t, dir, "plan", "--refresh")
	assert.Contains(t, out, "No changes")

	// Docker can't change a healthcheck in place, so drift shows when a
	// container made outside Picklr with another check is imported.
	mustRun(t, dir, "state", "rm", "docker_container.picklr-e2e-healthcheck")
	cleanup()
	require.NoError(t, exec.Command("docker", "run", "-d", "--name", "picklr-e2e-healthcheck",
		"--health-cmd", "true", "--health-interval", "30s", "alpine:3.20", "sleep", "300").Run())
	id, ok := dockerInspect(t, "container", "picklr-e2e-healthcheck", "{{.Id}}")
	require.True(t, ok)
	mustRun(t, dir, "import", "docker_container.picklr-e2e-healthcheck", strings.TrimSpace(id))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "will be replaced")
	assert.Contains(t, out, "healthcheck")
}
