package e2e

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const containerNamespacesConfig = `amends "picklr:/Config.pkl"

docker {
  containers {
    ["picklr-e2e-ns-main"] {
      image = "alpine:3.20"
      command { "sleep"; "300" }
      ipcMode = "shareable"
      runtime = "runc"
    }
    ["picklr-e2e-ns-side"] {
      image = "alpine:3.20"
      command { "sleep"; "300" }
      pidMode = "container:picklr-e2e-ns-main"
      ipcMode = "container:picklr-e2e-ns-main"
      dependsOn { "docker_container.picklr-e2e-ns-main" }
    }
  }
}
`

// TestContainerNamespaces checks shared PID and IPC namespaces and the
// runtime, and that a refreshed plan is clean (Docker may record the shared
// container by ID).
func TestContainerNamespaces(t *testing.T) {
	requireAlpine(t)
	cleanup := func() {
		_ = exec.Command("docker", "rm", "-f", "picklr-e2e-ns-side", "picklr-e2e-ns-main").Run()
	}
	cleanup()
	t.Cleanup(cleanup)

	dir := t.TempDir()
	writeConfig(t, dir, containerNamespacesConfig)
	out, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)

	got, ok := dockerInspect(t, "container", "picklr-e2e-ns-main", "{{.HostConfig.IpcMode}} {{.HostConfig.Runtime}}")
	require.True(t, ok)
	assert.Equal(t, "shareable runc", strings.TrimSpace(got))

	ps, err := exec.Command("docker", "exec", "picklr-e2e-ns-side", "ps", "-o", "args").Output()
	require.NoError(t, err)
	assert.Equal(t, 2, strings.Count(string(ps), "sleep 300"), "the side container sees the main container's processes: %s", ps)

	out, err = run(t, dir, "plan", "--refresh")
	require.NoError(t, err, out)
	assert.Contains(t, out, "No changes")

	writeConfig(t, dir, strings.Replace(containerNamespacesConfig, `pidMode = "container:picklr-e2e-ns-main"`, `pidMode = "host"`, 1))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "will be replaced")
}
