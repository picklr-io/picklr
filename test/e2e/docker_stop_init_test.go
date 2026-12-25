package e2e

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const containerStopInitConfig = `amends "picklr:/Config.pkl"

docker {
  containers {
    ["picklr-e2e-stop-init"] {
      image = "alpine:3.20"
      command { "sleep"; "300" }
      stopSignal = "SIGINT"
      stopTimeout = 2.s
      init = true
    }
  }
}
`

// TestContainerStopInit checks the stop signal and timeout and the init
// process, and that a refreshed plan is clean.
func TestContainerStopInit(t *testing.T) {
	requireAlpine(t)
	cleanup := func() { _ = exec.Command("docker", "rm", "-f", "picklr-e2e-stop-init").Run() }
	cleanup()
	t.Cleanup(cleanup)

	dir := t.TempDir()
	writeConfig(t, dir, containerStopInitConfig)
	out, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)

	got, ok := dockerInspect(t, "container", "picklr-e2e-stop-init",
		"{{.Config.StopSignal}} {{.Config.StopTimeout}} {{.HostConfig.Init}}")
	require.True(t, ok)
	assert.Equal(t, "SIGINT 2 true", strings.TrimSpace(got))

	pid1, err := exec.Command("docker", "exec", "picklr-e2e-stop-init", "cat", "/proc/1/comm").Output()
	require.NoError(t, err)
	assert.NotEqual(t, "sleep", strings.TrimSpace(string(pid1)), "an init process runs as PID 1")

	out, err = run(t, dir, "plan", "--refresh")
	require.NoError(t, err, out)
	assert.Contains(t, out, "No changes")

	writeConfig(t, dir, strings.Replace(containerStopInitConfig, `"SIGINT"`, `"SIGTERM"`, 1))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "will be replaced")
}
