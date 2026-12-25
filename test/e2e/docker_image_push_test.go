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

const imagePushConfig = `amends "picklr:/Config.pkl"

docker {
  registryAuth {
    [%q] { username = "picklr"; password = "picklr-pass" }
  }
  images {
    [%q] {
      buildContext = %q
      tags { %s }
      push = true
    }
  }
}
`

// TestDockerImagePush builds an image and pushes it with its tags to a
// registry that requires a login, records the digest, and pushes a tag added
// later in place.
func TestDockerImagePush(t *testing.T) {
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
	auth := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(auth, "htpasswd"), []byte(registryHtpasswd), 0o644))
	const name = "picklr-e2e-push-registry"
	_, _ = docker("rm", "-f", name)
	out, err := docker("run", "-d", "--name", name, "-p", "127.0.0.1::5000", "-v", auth+":/auth",
		"-e", "REGISTRY_AUTH=htpasswd", "-e", "REGISTRY_AUTH_HTPASSWD_REALM=picklr",
		"-e", "REGISTRY_AUTH_HTPASSWD_PATH=/auth/htpasswd", "registry:2")
	require.NoError(t, err, out)
	t.Cleanup(func() { _, _ = docker("rm", "-f", name) })
	out, err = docker("port", name, "5000/tcp")
	require.NoError(t, err, out)
	port := strings.TrimSpace(strings.Split(out, "\n")[0])
	registry := "localhost:" + port[strings.LastIndex(port, ":")+1:]
	repo := registry + "/picklr-e2e/app"
	t.Cleanup(func() {
		for _, tag := range []string{"1", "latest", "edge"} {
			_, _ = docker("rmi", "-f", repo+":"+tag)
		}
	})
	tagsList := func() string {
		var body []byte
		for i := 0; i < 20; i++ { // the registry takes a moment to listen
			body, err = exec.Command("curl", "-sf", "-u", "picklr:picklr-pass", "http://"+registry+"/v2/picklr-e2e/app/tags/list").CombinedOutput()
			if err == nil {
				break
			}
			time.Sleep(500 * time.Millisecond)
		}
		return string(body)
	}
	tagsList() // wait for the registry

	dir := t.TempDir()
	ctx := filepath.Join(dir, "app")
	require.NoError(t, os.MkdirAll(ctx, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(ctx, "Dockerfile"), []byte("FROM alpine:3.20\nLABEL picklr=push\n"), 0o644))

	writeConfig(t, dir, fmt.Sprintf(imagePushConfig, registry, repo+":1", ctx, fmt.Sprintf("%q", repo+":latest")))
	out, err = run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	list := tagsList()
	assert.Contains(t, list, `"1"`)
	assert.Contains(t, list, `"latest"`)
	out = mustRun(t, dir, "state", "show", "docker_image."+repo+":1", "--json")
	assert.Contains(t, out, `"repo_digest": "`+repo+"@sha256:")

	writeConfig(t, dir, fmt.Sprintf(imagePushConfig, registry, repo+":1", ctx, fmt.Sprintf("%q; %q", repo+":latest", repo+":edge")))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "will be updated in-place")
	mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, tagsList(), `"edge"`)

	mustRun(t, dir, "destroy", "--auto-approve")
	assert.Contains(t, tagsList(), `"1"`, "destroy leaves the registry alone")
}
