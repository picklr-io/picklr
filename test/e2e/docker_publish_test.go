package e2e

import (
	"os/exec"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const containerPublishConfig = `amends "picklr:/Config.pkl"

docker {
  containers {
    ["picklr-e2e-publish"] {
      image = "alpine:3.20"
      command { "sleep"; "300" }
      ports { ["18431"] = 81 }
      publish {
        new { containerPort = 80; hostPort = 18430; hostIp = "127.0.0.1" }
        new { containerPort = 53; protocol = "udp" }
      }
    }
  }
}
`

// TestContainerPublish checks published ports with a host address, a
// protocol and a daemon-picked host port, that state records the bound port,
// and that a refreshed plan is clean alongside ports.
func TestContainerPublish(t *testing.T) {
	requireAlpine(t)
	cleanup := func() { _ = exec.Command("docker", "rm", "-f", "picklr-e2e-publish").Run() }
	cleanup()
	t.Cleanup(cleanup)

	dir := t.TempDir()
	writeConfig(t, dir, containerPublishConfig)
	out, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)

	got, ok := dockerInspect(t, "container", "picklr-e2e-publish",
		`{{range $p, $b := .HostConfig.PortBindings}}{{$p}}={{range $b}}{{.HostIp}}:{{.HostPort}}{{end}} {{end}}`)
	require.True(t, ok)
	assert.Contains(t, got, "80/tcp=127.0.0.1:18430")
	assert.Contains(t, got, "53/udp=:")
	assert.Contains(t, got, "81/tcp=0.0.0.0:18431")

	out, err = run(t, dir, "state", "show", "docker_container.picklr-e2e-publish", "--json")
	require.NoError(t, err, out)
	assert.Contains(t, out, `"published_ports"`)
	assert.Contains(t, out, `"53/udp"`)
	assert.Contains(t, out, `"80/tcp": 18430`)

	out, err = run(t, dir, "plan", "--refresh")
	require.NoError(t, err, out)
	assert.Contains(t, out, "No changes")
}
