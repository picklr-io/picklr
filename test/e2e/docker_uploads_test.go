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

const uploadsConfig = `amends "picklr:/Config.pkl"

docker {
  containers {
    ["picklr-e2e-uploads"] {
      image = "alpine:3.20"
      command { "/usr/local/bin/start.sh" }
      uploads {
        new { path = "/etc/app/app.conf"; content = "workers = WORKERS\n" }
        new { path = "/usr/local/bin/start.sh"; source = "./start.sh"; mode = 0o755 }
      }
    }
  }
}
`

// TestDockerUploads checks that uploaded files are in the container before
// it starts (its command is an uploaded script), with their modes, and that
// changing one replaces the container.
func TestDockerUploads(t *testing.T) {
	requireAlpine(t)
	cleanup := func() { _ = exec.Command("docker", "rm", "-f", "picklr-e2e-uploads").Run() }
	cleanup()
	t.Cleanup(cleanup)

	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "start.sh"), []byte("#!/bin/sh\nexec sleep 300\n"), 0o644))
	writeConfig(t, dir, strings.Replace(uploadsConfig, "WORKERS", "2", 1))
	out, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)

	cat, err := exec.Command("docker", "exec", "picklr-e2e-uploads", "cat", "/etc/app/app.conf").CombinedOutput()
	require.NoError(t, err, string(cat))
	assert.Equal(t, "workers = 2\n", string(cat))
	perms, err := exec.Command("docker", "exec", "picklr-e2e-uploads", "stat", "-c", "%a", "/usr/local/bin/start.sh", "/etc/app/app.conf").CombinedOutput()
	require.NoError(t, err, string(perms))
	assert.Equal(t, "755\n644\n", string(perms))

	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes", out)

	writeConfig(t, dir, strings.Replace(uploadsConfig, "WORKERS", "4", 1))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "docker_container.picklr-e2e-uploads will be replaced", out)
	out, err = run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	cat, err = exec.Command("docker", "exec", "picklr-e2e-uploads", "cat", "/etc/app/app.conf").CombinedOutput()
	require.NoError(t, err, string(cat))
	assert.Equal(t, "workers = 4\n", string(cat))
}
