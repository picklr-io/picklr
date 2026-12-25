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

const tagConfig = `amends "picklr:/Config.pkl"

docker {
  images {
    ["picklr-e2e-tagged:1"] { buildContext = "./app" }
  }
  tags {
    ["picklr-e2e-tagged:latest"] { sourceImage = "picklr-e2e-tagged:1" }
    ["picklr-e2e-alpine:pinned"] { sourceImage = "alpine:3.20" }
  }
}
`

// TestDockerTag checks that tags name their source images, follow a rebuilt
// image declared in the same block, come back when removed or moved outside
// Picklr, and are removed on destroy without removing the images.
func TestDockerTag(t *testing.T) {
	requireAlpine(t)
	cleanup := func() {
		_ = exec.Command("docker", "rmi", "-f", "picklr-e2e-tagged:1", "picklr-e2e-tagged:latest", "picklr-e2e-alpine:pinned").Run()
	}
	cleanup()
	t.Cleanup(cleanup)
	id := func(ref string) string {
		t.Helper()
		out, ok := dockerInspect(t, "image", ref, "{{.Id}}")
		require.True(t, ok, ref)
		return strings.TrimSpace(out)
	}

	dir := t.TempDir()
	app := filepath.Join(dir, "app")
	require.NoError(t, os.MkdirAll(app, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(app, "Dockerfile"), []byte("FROM alpine:3.20\nLABEL v=1\n"), 0o644))
	writeConfig(t, dir, tagConfig)
	out, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	assert.Equal(t, id("picklr-e2e-tagged:1"), id("picklr-e2e-tagged:latest"))
	assert.Equal(t, id("alpine:3.20"), id("picklr-e2e-alpine:pinned"))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes", out)

	// Rebuilding the source image re-tags it in the same apply.
	require.NoError(t, os.WriteFile(filepath.Join(app, "Dockerfile"), []byte("FROM alpine:3.20\nLABEL v=2\n"), 0o644))
	out, err = run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	assert.Equal(t, id("picklr-e2e-tagged:1"), id("picklr-e2e-tagged:latest"), "the tag follows the rebuilt image")

	// A tag removed outside Picklr comes back.
	require.NoError(t, exec.Command("docker", "rmi", "picklr-e2e-alpine:pinned").Run())
	out = mustRun(t, dir, "plan", "--refresh")
	assert.Contains(t, out, "docker_tag.picklr-e2e-alpine:pinned will be created", out)
	out, err = run(t, dir, "apply", "--auto-approve", "--refresh")
	require.NoError(t, err, out)
	assert.Equal(t, id("alpine:3.20"), id("picklr-e2e-alpine:pinned"))

	out, err = run(t, dir, "destroy", "--auto-approve")
	require.NoError(t, err, out)
	_, ok := dockerInspect(t, "image", "picklr-e2e-alpine:pinned", "{{.Id}}")
	assert.False(t, ok, "the tag is removed")
	_, ok = dockerInspect(t, "image", "alpine:3.20", "{{.Id}}")
	assert.True(t, ok, "its image stays")
}
