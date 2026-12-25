package e2e

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const containerCPUIOConfig = `amends "picklr:/Config.pkl"

docker {
  containers {
    ["picklr-e2e-cpu-io"] {
      image = "alpine:3.20"
      command { "sleep"; "300" }
      LIMITS
    }
  }
}
`

// TestContainerCPUQuota sets the CFS period and quota and an IO weight (which
// Docker discards where the kernel lacks IO weights, without drift), changes the quota in
// place, treats a quota changed outside Picklr as drift, and replaces the
// container when the quota is removed.
func TestContainerCPUQuota(t *testing.T) {
	requireAlpine(t)
	cleanup := func() { _ = exec.Command("docker", "rm", "-f", "picklr-e2e-cpu-io").Run() }
	cleanup()
	t.Cleanup(cleanup)
	conf := func(limits string) string { return strings.Replace(containerCPUIOConfig, "LIMITS", limits, 1) }
	inspect := func(format string) string {
		v, ok := dockerInspect(t, "container", "picklr-e2e-cpu-io", format)
		require.True(t, ok, "container exists")
		return strings.TrimSpace(v)
	}

	dir := t.TempDir()
	writeConfig(t, dir, conf("cpuPeriod = 50000\n      cpuQuota = 25000\n      blkioWeight = 300"))
	out, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	id := inspect("{{.Id}}")
	assert.Equal(t, "50000 25000", inspect("{{.HostConfig.CpuPeriod}} {{.HostConfig.CpuQuota}}"))
	out = mustRun(t, dir, "plan", "--refresh")
	assert.Contains(t, out, "No changes")

	writeConfig(t, dir, conf("cpuPeriod = 50000\n      cpuQuota = 100000\n      blkioWeight = 300"))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "will be updated in-place")
	mustRun(t, dir, "apply", "--auto-approve")
	assert.Equal(t, id, inspect("{{.Id}}"), "updated, not replaced")
	assert.Equal(t, "100000", inspect("{{.HostConfig.CpuQuota}}"))

	require.NoError(t, exec.Command("docker", "update", "--cpu-quota", "30000", "picklr-e2e-cpu-io").Run())
	out = mustRun(t, dir, "refresh")
	assert.Contains(t, out, "docker_container.picklr-e2e-cpu-io: DRIFTED")
	mustRun(t, dir, "apply", "--auto-approve")
	assert.Equal(t, "100000", inspect("{{.HostConfig.CpuQuota}}"))
	assert.Equal(t, id, inspect("{{.Id}}"))

	writeConfig(t, dir, conf("cpuPeriod = 50000\n      blkioWeight = 300"))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "will be replaced", "Docker can't lift a quota in place")
}
