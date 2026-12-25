package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const containerHooksConfig = `amends "picklr:/Config.pkl"

docker {
  containers {
    ["picklr-e2e-hooks"] {
      image = "alpine:3.20"
      command { "sleep"; "300" }
      annotations { ["com.example.team"] = "core" }
      mounts {
        new { type = "bind"; source = "./out"; target = "/out" }
      }
      postStart {
        new { command { "sh"; "-c"; "echo $GREETING > /out/started" }; environment { ["GREETING"] = "hello" } }
      }
      preStop {
        new { command { "sh"; "-c"; "echo bye > /out/stopped" } }
      }
    }
  }
}
`

const failingHookConfig = `amends "picklr:/Config.pkl"

docker {
  containers {
    ["picklr-e2e-hooks-fail"] {
      image = "alpine:3.20"
      command { "sleep"; "300" }
      postStart {
        new { command { "sh"; "-c"; "echo no config; exit 3" } }
      }
    }
  }
}
`

// TestContainerHooks checks annotations, a postStart hook run after start,
// a preStop hook changed in place and run on destroy, and that a failing
// postStart fails the apply and removes the container.
func TestContainerHooks(t *testing.T) {
	requireAlpine(t)
	cleanup := func() {
		_ = exec.Command("docker", "rm", "-f", "picklr-e2e-hooks", "picklr-e2e-hooks-fail").Run()
	}
	cleanup()
	t.Cleanup(cleanup)

	dir := t.TempDir()
	out := filepath.Join(dir, "out")
	require.NoError(t, os.Mkdir(out, 0o777))
	writeConfig(t, dir, containerHooksConfig)
	res, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, res)

	got, ok := dockerInspect(t, "container", "picklr-e2e-hooks", `{{index .HostConfig.Annotations "com.example.team"}}`)
	require.True(t, ok)
	assert.Equal(t, "core", strings.TrimSpace(got))
	started, err := os.ReadFile(filepath.Join(out, "started"))
	require.NoError(t, err)
	assert.Equal(t, "hello\n", string(started))

	res, err = run(t, dir, "plan", "--refresh")
	require.NoError(t, err, res)
	assert.Contains(t, res, "No changes")

	writeConfig(t, dir, strings.Replace(containerHooksConfig, "echo bye", "echo goodbye", 1))
	res = mustRun(t, dir, "plan")
	assert.Contains(t, res, "will be updated in-place", res)
	res, err = run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, res)

	res, err = run(t, dir, "destroy", "--auto-approve")
	require.NoError(t, err, res)
	stopped, err := os.ReadFile(filepath.Join(out, "stopped"))
	require.NoError(t, err)
	assert.Equal(t, "goodbye\n", string(stopped), "the updated preStop hook ran")

	failDir := t.TempDir()
	writeConfig(t, failDir, failingHookConfig)
	res, err = run(t, failDir, "apply", "--auto-approve")
	require.Error(t, err)
	assert.Contains(t, res, "postStart hook 1")
	assert.Contains(t, res, "exited with code 3")
	assert.Contains(t, res, "no config")
	_, ok = dockerInspect(t, "container", "picklr-e2e-hooks-fail", "{{.Id}}")
	assert.False(t, ok, "the failed container was removed")
}
