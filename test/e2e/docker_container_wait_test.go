package e2e

import (
	"fmt"
	"os/exec"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const containerWaitConfig = `amends "picklr:/Config.pkl"

docker {
  containers {
    ["picklr-e2e-wait"] {
      image = "alpine:3.20"
      command { "sleep"; "300" }
      healthcheck {
        test { "CMD"; %q }
        interval = "1s"
        timeout = "1s"
        retries = 1
      }
      wait = true
      waitTimeout = 20.s
    }
  }
}
`

func requireAlpine(t *testing.T) {
	t.Helper()
	if !dockerAvailable() {
		t.Skip("no Docker daemon available")
	}
	if err := exec.Command("docker", "image", "inspect", "alpine:3.20").Run(); err != nil {
		if out, err := exec.Command("docker", "pull", "alpine:3.20").CombinedOutput(); err != nil {
			t.Skipf("cannot pull alpine:3.20: %s", out)
		}
	}
}

// TestContainerWait checks that wait holds the apply until the container is
// healthy, and fails it (removing the container) when it turns unhealthy.
func TestContainerWait(t *testing.T) {
	requireAlpine(t)
	cleanup := func() { _ = exec.Command("docker", "rm", "-f", "picklr-e2e-wait").Run() }
	cleanup()
	t.Cleanup(cleanup)

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(containerWaitConfig, "true"))
	out, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	health, ok := dockerInspect(t, "container", "picklr-e2e-wait", "{{.State.Health.Status}}")
	require.True(t, ok)
	assert.Equal(t, "healthy", health, "apply returned only once healthy")
	out, err = run(t, dir, "destroy", "--auto-approve")
	require.NoError(t, err, out)

	writeConfig(t, dir, fmt.Sprintf(containerWaitConfig, "false"))
	out, err = run(t, dir, "apply", "--auto-approve")
	require.Error(t, err, out)
	assert.Contains(t, out, "container is unhealthy: last probe exited 1")
	_, ok = dockerInspect(t, "container", "picklr-e2e-wait", "{{.Id}}")
	assert.False(t, ok, "the unhealthy container is removed")
}

const containerMustRunConfig = `amends "picklr:/Config.pkl"

docker {
  containers {
    ["picklr-e2e-mustrun"] {
      image = "alpine:3.20"
      command { "sh"; "-c"; "echo picklr-missing-config >&2; exit 7" }
      %s
    }
  }
}
`

// TestContainerMustRun checks that a container whose process exits at once
// fails the apply with its exit code and output, unless mustRun is false.
func TestContainerMustRun(t *testing.T) {
	requireAlpine(t)
	cleanup := func() { _ = exec.Command("docker", "rm", "-f", "picklr-e2e-mustrun").Run() }
	cleanup()
	t.Cleanup(cleanup)

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(containerMustRunConfig, ""))
	out, err := run(t, dir, "apply", "--auto-approve")
	require.Error(t, err, out)
	assert.Contains(t, out, "container exited with code 7")
	assert.Contains(t, out, "picklr-missing-config")
	assert.Contains(t, out, "mustRun = false")
	_, ok := dockerInspect(t, "container", "picklr-e2e-mustrun", "{{.Id}}")
	assert.False(t, ok, "the failed container is removed")

	writeConfig(t, dir, fmt.Sprintf(containerMustRunConfig, "mustRun = false"))
	out, err = run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	out, err = run(t, dir, "destroy", "--auto-approve")
	require.NoError(t, err, out)
}

const containerStoppedConfig = `amends "picklr:/Config.pkl"

docker {
  containers {
    ["picklr-e2e-stopped"] {
      image = "alpine:3.20"
      command { "sleep"; "300" }
    }
  }
}
`

// TestContainerStoppedOutside checks that refresh reports a container
// stopped outside Picklr, and the next apply starts it again.
func TestContainerStoppedOutside(t *testing.T) {
	requireAlpine(t)
	const name = "picklr-e2e-stopped"
	cleanup := func() { _ = exec.Command("docker", "rm", "-f", name).Run() }
	cleanup()
	t.Cleanup(cleanup)

	dir := t.TempDir()
	writeConfig(t, dir, containerStoppedConfig)
	out, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	require.NoError(t, exec.Command("docker", "stop", "-t", "0", name).Run())

	mustRun(t, dir, "refresh")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "will be replaced", out)
	assert.Contains(t, out, "running")
	out, err = run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	running, _ := dockerInspect(t, "container", name, "{{.State.Running}}")
	assert.Equal(t, "true", running)
	out = mustRun(t, dir, "plan", "--refresh")
	assert.Contains(t, out, "No changes", out)

	out, err = run(t, dir, "destroy", "--auto-approve")
	require.NoError(t, err, out)
}
