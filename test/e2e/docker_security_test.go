package e2e

import (
	"os/exec"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const containerSecurityConfig = `amends "picklr:/Config.pkl"

docker {
  containers {
    ["picklr-e2e-hardened"] {
      image = "alpine:3.20"
      command { "sleep"; "300" }
      capDrop { "ALL" }
      capAdd { "net_bind_service" }
      readOnly = true
      securityOpt { "no-new-privileges" }
    }
  }
}
`

// TestContainerSecurity checks capabilities, a read-only root filesystem and
// security options, and that a refreshed plan is clean.
func TestContainerSecurity(t *testing.T) {
	requireAlpine(t)
	cleanup := func() { _ = exec.Command("docker", "rm", "-f", "picklr-e2e-hardened").Run() }
	cleanup()
	t.Cleanup(cleanup)

	dir := t.TempDir()
	writeConfig(t, dir, containerSecurityConfig)
	out, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)

	got, ok := dockerInspect(t, "container", "picklr-e2e-hardened",
		"{{.HostConfig.CapDrop}} {{.HostConfig.CapAdd}} {{.HostConfig.ReadonlyRootfs}} {{.HostConfig.SecurityOpt}}")
	require.True(t, ok)
	assert.Contains(t, got, "ALL")
	assert.Contains(t, got, "NET_BIND_SERVICE")
	assert.Contains(t, got, "true [no-new-privileges]")

	err = exec.Command("docker", "exec", "picklr-e2e-hardened", "touch", "/picklr").Run()
	assert.Error(t, err, "the root filesystem is read-only")

	out, err = run(t, dir, "plan", "--refresh")
	require.NoError(t, err, out)
	assert.Contains(t, out, "No changes")
}
