package e2e

import (
	"os/exec"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const containerPlatformConfig = `amends "picklr:/Config.pkl"

docker {
  containers {
    ["picklr-e2e-platform"] {
      image = "alpine:3.20"
      command { "sleep"; "300" }
      platform = "linux/ARCH"
      hostname = "box"
      domainname = "corp.example"
    }
  }
}
`

// TestContainerPlatform creates a container for the host's platform with a
// domain name, checks that a refreshed plan is clean (the platform read from
// the container's image), and that a domain name change replaces it.
func TestContainerPlatform(t *testing.T) {
	requireAlpine(t)
	cleanup := func() { _ = exec.Command("docker", "rm", "-f", "picklr-e2e-platform").Run() }
	cleanup()
	t.Cleanup(cleanup)
	config := strings.Replace(containerPlatformConfig, "ARCH", runtime.GOARCH, 1)

	dir := t.TempDir()
	writeConfig(t, dir, config)
	out, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)

	got, ok := dockerInspect(t, "container", "picklr-e2e-platform", "{{.Config.Domainname}} {{.Platform}}")
	require.True(t, ok)
	assert.Equal(t, "corp.example linux", strings.TrimSpace(got))

	out, err = run(t, dir, "plan", "--refresh")
	require.NoError(t, err, out)
	assert.Contains(t, out, "No changes")

	writeConfig(t, dir, strings.Replace(config, `"corp.example"`, `"other.example"`, 1))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "will be replaced")
}
