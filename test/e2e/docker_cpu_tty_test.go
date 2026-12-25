package e2e

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const containerCPUTTYConfig = `amends "picklr:/Config.pkl"

docker {
  containers {
    ["picklr-e2e-cpu-tty"] {
      image = "alpine:3.20"
      command { "sh" }
      tty = true
      stdinOpen = true
      groupAdd { "audio"; "1234" }
      CPU
    }
  }
}
`

// TestContainerCPUAndTTY checks a terminal, open stdin and extra groups,
// changes CPU shares and the cpuset in place, and treats shares changed
// outside Picklr as drift.
func TestContainerCPUAndTTY(t *testing.T) {
	requireAlpine(t)
	cleanup := func() { _ = exec.Command("docker", "rm", "-f", "picklr-e2e-cpu-tty").Run() }
	cleanup()
	t.Cleanup(cleanup)
	conf := func(cpu string) string { return strings.Replace(containerCPUTTYConfig, "CPU", cpu, 1) }
	inspect := func(format string) string {
		v, ok := dockerInspect(t, "container", "picklr-e2e-cpu-tty", format)
		require.True(t, ok, "container exists")
		return strings.TrimSpace(v)
	}

	dir := t.TempDir()
	writeConfig(t, dir, conf("cpuShares = 512\n      cpusetCpus = \"0\""))
	out, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	id := inspect("{{.Id}}")
	assert.Equal(t, "true true [audio 1234] 512 0", inspect("{{.Config.Tty}} {{.Config.OpenStdin}} {{.HostConfig.GroupAdd}} {{.HostConfig.CpuShares}} {{.HostConfig.CpusetCpus}}"))
	groups, err := exec.Command("docker", "exec", "picklr-e2e-cpu-tty", "id", "-G").CombinedOutput()
	require.NoError(t, err, string(groups))
	assert.Contains(t, string(groups), "1234")
	out = mustRun(t, dir, "plan", "--refresh")
	assert.Contains(t, out, "No changes")

	writeConfig(t, dir, conf("cpuShares = 256\n      cpusetCpus = \"0-0\""))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "will be updated in-place")
	mustRun(t, dir, "apply", "--auto-approve")
	assert.Equal(t, id, inspect("{{.Id}}"), "updated, not replaced")
	assert.Equal(t, "256 0-0", inspect("{{.HostConfig.CpuShares}} {{.HostConfig.CpusetCpus}}"))

	require.NoError(t, exec.Command("docker", "update", "--cpu-shares", "100", "picklr-e2e-cpu-tty").Run())
	out = mustRun(t, dir, "refresh")
	assert.Contains(t, out, "docker_container.picklr-e2e-cpu-tty: DRIFTED")
	mustRun(t, dir, "apply", "--auto-approve")
	assert.Equal(t, "256", inspect("{{.HostConfig.CpuShares}}"))
	assert.Equal(t, id, inspect("{{.Id}}"))

	writeConfig(t, dir, conf(""))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "will be replaced", "Docker can't lift CPU settings in place")
}
