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

const triggersConfig = `amends "picklr:/Config.pkl"

docker {
  containers {
    ["picklr-e2e-triggers"] {
      image = "alpine:3.20"
      command { "sleep"; "300" }
      triggers { ["config"] = read("app.conf").text.sha256 }
    }
  }
  images {
    ["alpine:3.20"] {
      keepLocally = true
      triggers { ["base"] = "TRIGGER" }
    }
  }
}
`

// TestDockerTriggers checks that a container whose trigger (a hash of a
// file it uses) changes is replaced, and that an image trigger change plans
// a replacement too.
func TestDockerTriggers(t *testing.T) {
	requireAlpine(t)
	cleanup := func() { _ = exec.Command("docker", "rm", "-f", "picklr-e2e-triggers").Run() }
	cleanup()
	t.Cleanup(cleanup)

	dir := t.TempDir()
	conf := filepath.Join(dir, "app.conf")
	require.NoError(t, os.WriteFile(conf, []byte("workers = 2\n"), 0o644))
	writeConfig(t, dir, strings.Replace(triggersConfig, "TRIGGER", "1", 1))
	out, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	first, ok := dockerInspect(t, "container", "picklr-e2e-triggers", "{{.Id}}")
	require.True(t, ok)

	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes", out)

	require.NoError(t, os.WriteFile(conf, []byte("workers = 4\n"), 0o644))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "docker_container.picklr-e2e-triggers will be replaced", out)
	out, err = run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	second, ok := dockerInspect(t, "container", "picklr-e2e-triggers", "{{.Id}}")
	require.True(t, ok)
	assert.NotEqual(t, first, second, "a new container")

	writeConfig(t, dir, strings.Replace(triggersConfig, "TRIGGER", "2", 1))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "docker_image.alpine:3.20 will be replaced", out)
}
