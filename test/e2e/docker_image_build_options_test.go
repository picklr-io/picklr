package e2e

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const imageBuildOptionsConfig = `amends "picklr:/Config.pkl"

docker {
  images {
    ["picklr-e2e-build-opts:1"] {
      buildContext = "./app"
      extraHosts { ["mirror.internal"] = "10.0.0.5" }
      shmSize = 96.mib
      network = "host"
      force = %v
    }
  }
}
`

// TestDockerImageBuildOptions checks build-time extra hosts and /dev/shm
// size, that force rebuilds without the cache, and that changing other build
// options updates in place.
func TestDockerImageBuildOptions(t *testing.T) {
	requireAlpine(t)
	const image = "picklr-e2e-build-opts:1"
	t.Cleanup(func() { _ = exec.Command("docker", "rmi", "-f", image).Run() })

	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "app"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "app", "Dockerfile"), []byte(
		"FROM alpine:3.20\nRUN grep mirror.internal /etc/hosts > /hosts.txt && df -k /dev/shm | tail -1 > /shm.txt && cat /proc/sys/kernel/random/uuid > /stamp\n"), 0o644))
	writeConfig(t, dir, fmt.Sprintf(imageBuildOptionsConfig, false))
	out, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)

	cat := func(path string) string {
		b, err := exec.Command("docker", "run", "--rm", image, "cat", path).Output()
		require.NoError(t, err)
		return strings.TrimSpace(string(b))
	}
	assert.Contains(t, cat("/hosts.txt"), "10.0.0.5")
	assert.Contains(t, strings.Fields(cat("/shm.txt")), "98304", "a 96 MiB /dev/shm")
	stamp := cat("/stamp")

	writeConfig(t, dir, strings.Replace(fmt.Sprintf(imageBuildOptionsConfig, false), "shmSize = 96.mib", "shmSize = 128.mib\n      noCache = true", 1))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "will be updated in-place", out)

	writeConfig(t, dir, fmt.Sprintf(imageBuildOptionsConfig, true))
	out, err = run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	assert.NotEqual(t, stamp, cat("/stamp"), "force rebuilds without the cache")
}
