package e2e

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const containerOOMConfig = `amends "picklr:/Config.pkl"

docker {
  containers {
    ["picklr-e2e-oom"] {
      image = "alpine:3.20"
      command { "sleep"; "300" }
      memory = 64.mib
      oomScoreAdj = 500
      oomKillDisable = true
      memorySwappiness = 10
    }
  }
}
`

// TestContainerOOM checks the OOM score adjustment, OOM-killer opt-out and
// swappiness, that a refreshed plan is clean (also where Docker discards the
// latter two), and that a change replaces the container.
func TestContainerOOM(t *testing.T) {
	requireAlpine(t)
	cleanup := func() { _ = exec.Command("docker", "rm", "-f", "picklr-e2e-oom").Run() }
	cleanup()
	t.Cleanup(cleanup)

	dir := t.TempDir()
	writeConfig(t, dir, containerOOMConfig)
	out, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)

	got, ok := dockerInspect(t, "container", "picklr-e2e-oom",
		"{{.HostConfig.OomScoreAdj}} {{.HostConfig.OomKillDisable}} {{.HostConfig.MemorySwappiness}}")
	require.True(t, ok)
	// On cgroup v2 hosts Docker discards the OOM-killer opt-out and
	// swappiness, leaving them unset; refresh must not call that drift.
	assert.Contains(t, []string{"500 true 10", "500 <nil> <nil>"}, strings.TrimSpace(got))

	out, err = run(t, dir, "plan", "--refresh")
	require.NoError(t, err, out)
	assert.Contains(t, out, "No changes")

	writeConfig(t, dir, strings.Replace(containerOOMConfig, "oomScoreAdj = 500", "oomScoreAdj = -100", 1))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "will be replaced")
}
