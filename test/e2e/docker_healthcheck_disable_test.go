package e2e

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const healthcheckDisableConfig = `amends "picklr:/Config.pkl"

docker {
  containers {
    ["picklr-e2e-hc-off"] {
      image = "alpine:3.20"
      command { "sleep"; "300" }
      healthcheck { disable = true }
      wait = true
    }
  }
}
`

// TestHealthcheckDisable checks that a container can turn off the image's
// healthcheck (test NONE), that wait then waits for it to run, and that a
// refreshed plan is clean.
func TestHealthcheckDisable(t *testing.T) {
	requireAlpine(t)
	cleanup := func() { _ = exec.Command("docker", "rm", "-f", "picklr-e2e-hc-off").Run() }
	cleanup()
	t.Cleanup(cleanup)

	dir := t.TempDir()
	writeConfig(t, dir, healthcheckDisableConfig)
	out, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)

	got, ok := dockerInspect(t, "container", "picklr-e2e-hc-off", "{{.Config.Healthcheck.Test}} {{.State.Running}}")
	require.True(t, ok)
	assert.Equal(t, "[NONE] true", strings.TrimSpace(got))

	out, err = run(t, dir, "plan", "--refresh")
	require.NoError(t, err, out)
	assert.Contains(t, out, "No changes")

	writeConfig(t, dir, strings.Replace(healthcheckDisableConfig, `healthcheck { disable = true }`,
		`healthcheck { test { "CMD"; "true" }; interval = "1s" }`, 1))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "will be replaced")
}
