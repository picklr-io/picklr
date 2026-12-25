package e2e

import (
	"os/exec"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const containerNetworksConfig = `amends "picklr:/Config.pkl"

docker {
  networks {
    ["picklr-e2e-front"] {}
    ["picklr-e2e-back"] {}
  }
  volumes {
    ["picklr-e2e-tmpfs"] {
      driverOpts { ["type"] = "tmpfs"; ["device"] = "tmpfs"; ["o"] = "size=1m" }
      labels { ["team"] = "picklr" }
    }
  }
  containers {
    ["picklr-e2e-aliased"] {
      image = "alpine:3.20"
      command { "sleep"; "300" }
      networks {
        "picklr-e2e-front"
        "picklr-e2e-back"
      }
      networkAliases { "api"; "api.internal" }
      volumes { "picklr-e2e-tmpfs:/data" }
      // Literal names (with dependsOn for ordering) so refresh can compare
      // the networks: recorded ptr:// references aren't checked for drift.
      dependsOn { "docker_volume.picklr-e2e-tmpfs"; "docker_network.picklr-e2e-front"; "docker_network.picklr-e2e-back" }
    }
  }
}
`

// TestContainerNetworksAndVolumeOptions checks that a container joins every
// listed network with its aliases, that a volume gets its driver options and
// labels, and that a refreshed plan is clean.
func TestContainerNetworksAndVolumeOptions(t *testing.T) {
	requireAlpine(t)
	cleanup := func() {
		_ = exec.Command("docker", "rm", "-f", "picklr-e2e-aliased").Run()
		_ = exec.Command("docker", "network", "rm", "picklr-e2e-front", "picklr-e2e-back").Run()
		_ = exec.Command("docker", "volume", "rm", "picklr-e2e-tmpfs").Run()
	}
	cleanup()
	t.Cleanup(cleanup)

	dir := t.TempDir()
	writeConfig(t, dir, containerNetworksConfig)
	out, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)

	for _, n := range []string{"picklr-e2e-front", "picklr-e2e-back"} {
		got, ok := dockerInspect(t, "container", "picklr-e2e-aliased",
			`{{with index .NetworkSettings.Networks "`+n+`"}}{{join .Aliases ","}}{{else}}missing{{end}}`)
		require.True(t, ok)
		assert.Contains(t, got, "api,api.internal", n)
	}
	got, ok := dockerInspect(t, "volume", "picklr-e2e-tmpfs", `{{.Options.type}} {{.Options.o}} {{.Labels.team}}`)
	require.True(t, ok)
	assert.Equal(t, "tmpfs size=1m picklr", got)

	out, err = run(t, dir, "plan", "--refresh")
	require.NoError(t, err, out)
	assert.Contains(t, out, "No changes")

	// Leaving a network outside Picklr is drift.
	require.NoError(t, exec.Command("docker", "network", "disconnect", "picklr-e2e-back", "picklr-e2e-aliased").Run())
	out, err = run(t, dir, "plan", "--refresh")
	require.NoError(t, err, out)
	assert.Contains(t, out, "docker_container.picklr-e2e-aliased will be replaced")

	out, err = run(t, dir, "destroy", "--auto-approve")
	require.NoError(t, err, out)
}
