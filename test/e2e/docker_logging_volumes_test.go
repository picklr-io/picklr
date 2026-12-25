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

const containerLoggingVolumesConfig = `amends "picklr:/Config.pkl"

docker {
  containers {
    ["picklr-e2e-binds"] {
      image = "alpine:3.20"
      command { "sleep"; "300" }
      volumes { "./data:/data" }
      secrets { new { source = "token"; target = "/run/secrets/token"; file = "token.txt" } }
      logging { driver = "json-file"; options { ["max-size"] = "1m"; ["max-file"] = "2" } }
    }
  }
}
`

// TestContainerLoggingVolumesDrift checks that a container with relative
// volume binds, a secret and logging options refreshes clean, and that an
// imported container without them is replaced.
func TestContainerLoggingVolumesDrift(t *testing.T) {
	requireAlpine(t)
	cleanup := func() { _ = exec.Command("docker", "rm", "-f", "picklr-e2e-binds").Run() }
	cleanup()
	t.Cleanup(cleanup)

	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "data"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "token.txt"), []byte("s3cret"), 0o644))
	writeConfig(t, dir, containerLoggingVolumesConfig)
	out, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	token, err := exec.Command("docker", "exec", "picklr-e2e-binds", "cat", "/run/secrets/token").CombinedOutput()
	require.NoError(t, err, string(token))
	assert.Equal(t, "s3cret", string(token))

	out = mustRun(t, dir, "plan", "--refresh")
	assert.Contains(t, out, "No changes")

	mustRun(t, dir, "state", "rm", "docker_container.picklr-e2e-binds")
	cleanup()
	require.NoError(t, exec.Command("docker", "run", "-d", "--name", "picklr-e2e-binds", "alpine:3.20", "sleep", "300").Run())
	id, ok := dockerInspect(t, "container", "picklr-e2e-binds", "{{.Id}}")
	require.True(t, ok)
	mustRun(t, dir, "import", "docker_container.picklr-e2e-binds", strings.TrimSpace(id))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "will be replaced")
	for _, attr := range []string{"volumes", "secrets", "logging"} {
		assert.Contains(t, out, attr)
	}
}
