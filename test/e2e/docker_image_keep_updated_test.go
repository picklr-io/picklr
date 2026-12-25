package e2e

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const keepUpdatedConfig = `amends "picklr:/Config.pkl"

docker {
  images {
    [%q] { keepUpdated = true }
  }
}
`

// TestDockerImageKeepUpdated pulls a tag from a local registry, records its
// digest, and plans a replacement that pulls it again once the tag is pushed
// with another image.
func TestDockerImageKeepUpdated(t *testing.T) {
	requireAlpine(t)
	docker := func(args ...string) (string, error) {
		out, err := exec.Command("docker", args...).CombinedOutput()
		return string(out), err
	}
	if _, err := docker("image", "inspect", "registry:2"); err != nil {
		if out, err := docker("pull", "registry:2"); err != nil {
			t.Skipf("cannot pull registry:2: %s", out)
		}
	}
	const name = "picklr-e2e-keep-updated-registry"
	_, _ = docker("rm", "-f", name)
	out, err := docker("run", "-d", "--name", name, "-p", "127.0.0.1::5000", "registry:2")
	require.NoError(t, err, out)
	t.Cleanup(func() { _, _ = docker("rm", "-f", name) })
	out, err = docker("port", name, "5000/tcp")
	require.NoError(t, err, out)
	port := strings.TrimSpace(strings.Split(out, "\n")[0])
	ref := "localhost:" + port[strings.LastIndex(port, ":")+1:] + "/picklr-e2e/base:live"
	t.Cleanup(func() { _, _ = docker("rmi", "-f", ref) })

	push := func() {
		t.Helper()
		var out string
		var err error
		for i := 0; i < 20; i++ { // the registry takes a moment to listen
			if out, err = docker("push", ref); err == nil {
				return
			}
			time.Sleep(500 * time.Millisecond)
		}
		require.NoError(t, err, out)
	}
	_, err = docker("tag", "alpine:3.20", ref)
	require.NoError(t, err)
	push()

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(keepUpdatedConfig, ref))
	out, err = run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	out = mustRun(t, dir, "state", "show", "docker_image."+ref, "--json")
	assert.Contains(t, out, `"repo_digest": "`)
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes", out)

	// Push another image under the same tag.
	build := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(build, "Dockerfile"), []byte("FROM alpine:3.20\nLABEL picklr=moved\n"), 0o644))
	out, err = docker("build", "-t", ref, build)
	require.NoError(t, err, out)
	push()

	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "will be replaced", out)
	assert.Contains(t, out, "contents changed, forces replacement")
	out, err = run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes", out)
}
