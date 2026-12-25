package e2e

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestUpdateLimits_Docker changes a container's PID limit, memory
// reservation and swap limit in place, and treats a PID limit changed
// outside Picklr as drift.
func TestUpdateLimits_Docker(t *testing.T) {
	requireAlpine(t)
	cleanup := func() { _ = exec.Command("docker", "rm", "-f", "picklr-e2e-limits2").Run() }
	cleanup()
	t.Cleanup(cleanup)
	conf := func(limits string) string {
		return strings.Replace(strings.ReplaceAll(dockerLimitsConfig, "picklr-e2e-limits", "picklr-e2e-limits2"), "LIMITS", limits, 1)
	}
	inspect := func(format string) string {
		v, ok := dockerInspect(t, "container", "picklr-e2e-limits2", format)
		require.True(t, ok, "container exists")
		return v
	}

	dir := t.TempDir()
	writeConfig(t, dir, conf("memory = 64.mib\n      memoryReservation = 32.mib\n      memorySwap = 128.mib\n      pidsLimit = 50"))
	mustRun(t, dir, "apply", "--auto-approve")
	id := inspect("{{.Id}}")
	assert.Equal(t, "33554432 134217728 50", inspect("{{.HostConfig.MemoryReservation}} {{.HostConfig.MemorySwap}} {{.HostConfig.PidsLimit}}"))
	out := mustRun(t, dir, "plan", "--refresh")
	assert.Contains(t, out, "No changes")

	writeConfig(t, dir, conf("memory = 64.mib\n      memoryReservation = 48.mib\n      memorySwap = \"unlimited\"\n      pidsLimit = 100"))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "docker_container.picklr-e2e-limits2 will be updated in-place")
	mustRun(t, dir, "apply", "--auto-approve")
	assert.Equal(t, id, inspect("{{.Id}}"), "updated, not replaced")
	assert.Equal(t, "50331648 -1 100", inspect("{{.HostConfig.MemoryReservation}} {{.HostConfig.MemorySwap}} {{.HostConfig.PidsLimit}}"))

	require.NoError(t, exec.Command("docker", "update", "--pids-limit", "7", "picklr-e2e-limits2").Run())
	out = mustRun(t, dir, "refresh")
	assert.Contains(t, out, "docker_container.picklr-e2e-limits2: DRIFTED")
	mustRun(t, dir, "apply", "--auto-approve")
	assert.Equal(t, "100", inspect("{{.HostConfig.PidsLimit}}"))
	assert.Equal(t, id, inspect("{{.Id}}"))
}
