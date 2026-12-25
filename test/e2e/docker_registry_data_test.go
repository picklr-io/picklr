package e2e

import (
	"fmt"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const registryDataConfig = `amends "picklr:/Config.pkl"
import "picklr:/docker/Data.pkl"

local img = new Data.RegistryImage { name = "base"; image = %q }
data { img }

docker {
  containers {
    ["picklr-e2e-pinned"] {
      image = img.output("name_with_digest")
      command { "sleep"; "300" }
    }
  }
}
outputs {
  ["digest"] = img.output("digest")
}
`

// TestDockerRegistryImageData reads a tag's digest from a local registry
// without pulling it, and runs a container pinned to that digest.
func TestDockerRegistryImageData(t *testing.T) {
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
	const name = "picklr-e2e-registry-data"
	_, _ = docker("rm", "-f", name, "picklr-e2e-pinned")
	out, err := docker("run", "-d", "--name", name, "-p", "127.0.0.1::5000", "registry:2")
	require.NoError(t, err, out)
	t.Cleanup(func() { _, _ = docker("rm", "-f", name, "picklr-e2e-pinned") })
	out, err = docker("port", name, "5000/tcp")
	require.NoError(t, err, out)
	port := strings.TrimSpace(strings.Split(out, "\n")[0])
	repo := "localhost:" + port[strings.LastIndex(port, ":")+1:] + "/picklr-e2e/data"
	ref := repo + ":v1"
	_, err = docker("tag", "alpine:3.20", ref)
	require.NoError(t, err)
	for i := 0; i < 20; i++ { // the registry takes a moment to listen
		if out, err = docker("push", ref); err == nil {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	require.NoError(t, err, out)
	// The digest the registry stores, as push reports it (the local
	// image's RepoDigests can name another manifest).
	var digest string
	if i := strings.Index(out, "digest: "); i >= 0 {
		digest = strings.Fields(out[i+len("digest: "):])[0]
	}
	require.NotEmpty(t, digest, out)
	_, _ = docker("rmi", ref, repo+"@"+digest) // not pulled: read from the registry
	t.Cleanup(func() { _, _ = docker("rmi", "-f", repo+"@"+digest) })

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(registryDataConfig, ref))
	out, err = run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	out = mustRun(t, dir, "output", "digest", "--raw")
	assert.Equal(t, digest, strings.TrimSpace(out))
	image, ok := dockerInspect(t, "container", "picklr-e2e-pinned", "{{.Config.Image}}")
	require.True(t, ok)
	assert.Equal(t, repo+"@"+digest, image)
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes", out)

	writeConfig(t, dir, fmt.Sprintf(registryDataConfig, repo+":missing"))
	out, err = run(t, dir, "plan")
	require.Error(t, err, out)
	assert.Contains(t, out, "registry image "+repo+":missing", out)
}
