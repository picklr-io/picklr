package e2e

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const dockerLimitsConfig = `amends "picklr:/Config.pkl"

docker {
  containers {
    ["picklr-e2e-limits"] {
      image = "alpine:3.20"
      command { "sleep"; "300" }
      LIMITS
    }
  }
}
`

// TestLimits_Docker changes a container's memory and CPU limits in place,
// restores limits changed outside Picklr, and replaces the container when a
// limit is removed.
func TestLimits_Docker(t *testing.T) {
	if !dockerAvailable() {
		t.Skip("no Docker daemon available")
	}
	cleanup := func() { _ = exec.Command("docker", "rm", "-f", "picklr-e2e-limits").Run() }
	cleanup()
	t.Cleanup(cleanup)
	conf := func(limits string) string { return strings.Replace(dockerLimitsConfig, "LIMITS", limits, 1) }
	inspect := func(format string) string {
		v, ok := dockerInspect(t, "container", "picklr-e2e-limits", format)
		require.True(t, ok, "container exists")
		return v
	}

	dir := t.TempDir()
	writeConfig(t, dir, conf("memory = 64.mib\n      cpus = 0.5"))
	mustRun(t, dir, "apply", "--auto-approve")
	id := inspect("{{.Id}}")
	assert.Equal(t, "67108864", inspect("{{.HostConfig.Memory}}"))
	assert.Equal(t, "500000000", inspect("{{.HostConfig.NanoCpus}}"))
	out := mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")

	// Raising the limits updates the running container.
	writeConfig(t, dir, conf("memory = 256.mib\n      cpus = 1"))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "docker_container.picklr-e2e-limits will be updated in-place")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	assert.Equal(t, id, inspect("{{.Id}}"), "updated, not replaced")
	assert.Equal(t, "268435456", inspect("{{.HostConfig.Memory}}"))
	assert.Equal(t, "1000000000", inspect("{{.HostConfig.NanoCpus}}"))
	out = mustRun(t, dir, "plan", "--refresh")
	assert.Contains(t, out, "No changes")

	// A limit changed outside Picklr is drift, and apply restores it in place.
	require.NoError(t, exec.Command("docker", "update", "--cpus", "2", "picklr-e2e-limits").Run())
	out = mustRun(t, dir, "refresh")
	assert.Contains(t, out, "docker_container.picklr-e2e-limits: DRIFTED")
	assert.Contains(t, out, "cpus")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	assert.Equal(t, "1000000000", inspect("{{.HostConfig.NanoCpus}}"))
	assert.Equal(t, id, inspect("{{.Id}}"))

	// Removing a limit can't be done in place: the container is replaced.
	writeConfig(t, dir, conf("cpus = 1"))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "docker_container.picklr-e2e-limits will be replaced")
	mustRun(t, dir, "apply", "--auto-approve")
	assert.NotEqual(t, id, inspect("{{.Id}}"))
	assert.Equal(t, "0", inspect("{{.HostConfig.Memory}}"))

	mustRun(t, dir, "destroy", "--auto-approve")
}
