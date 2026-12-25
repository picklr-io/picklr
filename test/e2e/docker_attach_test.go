package e2e

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const attachConfig = `amends "picklr:/Config.pkl"

docker {
  containers {
    ["picklr-e2e-job"] {
      image = "alpine:3.20"
      command { "sh"; "-c"; "sleep 2; echo migrated; exit CODE" }
      attach = true
      logs = true
    }
    ["picklr-e2e-after-job"] {
      image = "alpine:3.20"
      command { "sleep"; "300" }
      env { ["JOB_OUTPUT"] = "ptr://docker_container/picklr-e2e-job/container_logs" }
    }
  }
}
`

// TestDockerAttach checks that a run-once container is waited for (its
// dependent sees its recorded output), that its exited state isn't drift,
// and that a non-zero exit fails the apply and removes it.
func TestDockerAttach(t *testing.T) {
	requireAlpine(t)
	cleanup := func() {
		_ = exec.Command("docker", "rm", "-f", "picklr-e2e-job", "picklr-e2e-after-job").Run()
	}
	cleanup()
	t.Cleanup(cleanup)

	dir := t.TempDir()
	writeConfig(t, dir, strings.Replace(attachConfig, "CODE", "0", 1))
	out, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)

	env, ok := dockerInspect(t, "container", "picklr-e2e-after-job", "{{range .Config.Env}}{{println .}}{{end}}")
	require.True(t, ok)
	assert.Contains(t, env, "JOB_OUTPUT=migrated\n", "the dependent was created after the job finished")
	out = mustRun(t, dir, "state", "show", "docker_container.picklr-e2e-job")
	assert.Contains(t, out, "exit_code", out)

	out = mustRun(t, dir, "plan", "--refresh")
	assert.Contains(t, out, "No changes", "an exited run-once container isn't drift: "+out)

	writeConfig(t, dir, strings.Replace(attachConfig, "CODE", "3", 1))
	out, err = run(t, dir, "apply", "--auto-approve")
	require.Error(t, err, out)
	assert.Contains(t, out, "container exited with code 3", out)
	assert.Contains(t, out, "migrated", "the log tail: "+out)
	_, ok = dockerInspect(t, "container", "picklr-e2e-job", "{{.Id}}")
	assert.False(t, ok, "the failed job is removed")
}
