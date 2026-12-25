package e2e

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const dockerTagsConfig = `amends "picklr:/Config.pkl"

docker {
  images {
    ["picklr-e2e-tags:1"] {
      buildContext = %q
      tags { %s }
    }
  }
}
`

// TestDockerImageTags checks that extra tags are applied after a build,
// change in place, are restored when removed outside Picklr, and go away
// with the image on destroy.
func TestDockerImageTags(t *testing.T) {
	requireAlpine(t)
	images := []string{"picklr-e2e-tags:1", "picklr-e2e-tags:latest", "picklr-e2e-tags:stable", "picklr-e2e-tags:edge"}
	cleanup := func() {
		for _, i := range images {
			_ = exec.Command("docker", "rmi", "-f", i).Run()
		}
	}
	cleanup()
	t.Cleanup(cleanup)
	exists := func(image string) bool { _, ok := dockerInspect(t, "image", image, "{{.Id}}"); return ok }

	dir := t.TempDir()
	ctx := filepath.Join(dir, "app")
	require.NoError(t, os.MkdirAll(ctx, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(ctx, "Dockerfile"), []byte("FROM alpine:3.20\nLABEL picklr=tags\n"), 0o644))

	writeConfig(t, dir, fmt.Sprintf(dockerTagsConfig, ctx, `"picklr-e2e-tags:latest"; "picklr-e2e-tags:stable"`))
	mustRun(t, dir, "apply", "--auto-approve")
	id, _ := dockerInspect(t, "image", "picklr-e2e-tags:1", "{{.Id}}")
	latest, _ := dockerInspect(t, "image", "picklr-e2e-tags:latest", "{{.Id}}")
	assert.Equal(t, id, latest)
	assert.True(t, exists("picklr-e2e-tags:stable"))

	writeConfig(t, dir, fmt.Sprintf(dockerTagsConfig, ctx, `"picklr-e2e-tags:latest"; "picklr-e2e-tags:edge"`))
	out := mustRun(t, dir, "plan")
	assert.Contains(t, out, "will be updated in-place")
	mustRun(t, dir, "apply", "--auto-approve")
	assert.True(t, exists("picklr-e2e-tags:edge"))
	assert.False(t, exists("picklr-e2e-tags:stable"), "the removed tag is untagged")
	assert.True(t, exists("picklr-e2e-tags:1"), "the image itself stays")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// A tag removed outside Picklr is drift, restored in place.
	require.NoError(t, exec.Command("docker", "rmi", "picklr-e2e-tags:edge").Run())
	out = mustRun(t, dir, "refresh")
	assert.Contains(t, out, "docker_image.picklr-e2e-tags:1: DRIFTED")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "will be updated in-place")
	mustRun(t, dir, "apply", "--auto-approve")
	edge, _ := dockerInspect(t, "image", "picklr-e2e-tags:edge", "{{.Id}}")
	assert.Equal(t, id, edge, "the tag is back on the image")

	mustRun(t, dir, "destroy", "--auto-approve")
	for _, i := range images {
		assert.False(t, exists(i), i)
	}
}
