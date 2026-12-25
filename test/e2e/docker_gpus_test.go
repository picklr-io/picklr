package e2e

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const gpusConfig = `amends "picklr:/Config.pkl"

docker {
  containers {
    ["picklr-e2e-gpus"] {
      image = "alpine:3.20"
      command { "sleep"; "300" }
      gpus { new { count = "all" } }
    }
  }
}
`

// TestContainerGpus checks that GPU requests reach Docker: hosts without a
// GPU driver (like CI) refuse them with the daemon's error, and a host with
// one creates the container with the request. A container that can't start
// is removed, so a retry isn't blocked by its name. A request naming both a
// count and device IDs fails validation.
func TestContainerGpus(t *testing.T) {
	requireAlpine(t)
	cleanup := func() { _ = exec.Command("docker", "rm", "-f", "picklr-e2e-gpus").Run() }
	cleanup()
	t.Cleanup(cleanup)

	dir := t.TempDir()
	writeConfig(t, dir, gpusConfig)
	out, err := run(t, dir, "apply", "--auto-approve")
	if err != nil {
		// The daemon's wording depends on its version ("could not select
		// device driver", "failed to discover GPU vendor from CDI").
		assert.Contains(t, out, "failed to start container", out)
		assert.Regexp(t, "device driver|GPU", out)
		_, ok := dockerInspect(t, "container", "picklr-e2e-gpus", "{{.Id}}")
		assert.False(t, ok, "the container that couldn't start was removed")
		out, err = run(t, dir, "apply", "--auto-approve")
		require.Error(t, err)
		assert.NotContains(t, out, "is already in use", "nothing left behind blocks a retry")
	} else {
		got, ok := dockerInspect(t, "container", "picklr-e2e-gpus", "{{range .HostConfig.DeviceRequests}}{{.Count}} {{.Capabilities}}{{end}}")
		require.True(t, ok)
		assert.Equal(t, "-1 [[gpu]]", strings.TrimSpace(got))
	}

	writeConfig(t, dir, strings.Replace(gpusConfig, `new { count = "all" }`, `new { count = 1; deviceIds { "0" } }`, 1))
	out, err = run(t, dir, "validate")
	require.Error(t, err, out)
	assert.Contains(t, out, "count == null")
}
