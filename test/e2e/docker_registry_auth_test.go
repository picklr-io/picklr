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

// htpasswd for user "picklr", password "picklr-pass" (bcrypt).
const registryHtpasswd = "picklr:$2a$10$c5Lr.kUA6PG52cXmLMhVz.SgGt82y/JOPXaQelWWqIOJFI1nGzph.\n"

const registryImageConfig = `amends "picklr:/Config.pkl"

docker {
%s
  images {
    [%q] {}
  }
}
`

// TestDockerRegistryAuth pulls an image from a registry that requires a
// login, with credentials from registryAuth, and checks the password is
// masked in plan and state output.
func TestDockerRegistryAuth(t *testing.T) {
	if !dockerAvailable() {
		t.Skip("no Docker daemon available")
	}
	docker := func(args ...string) (string, error) {
		out, err := exec.Command("docker", args...).CombinedOutput()
		return string(out), err
	}
	for _, img := range []string{"registry:2", "alpine:3.20"} {
		if _, err := docker("image", "inspect", img); err != nil {
			if out, err := docker("pull", img); err != nil {
				t.Skipf("cannot pull %s: %s", img, out)
			}
		}
	}

	auth := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(auth, "htpasswd"), []byte(registryHtpasswd), 0o644))
	const name = "picklr-e2e-registry"
	_, _ = docker("rm", "-f", name)
	out, err := docker("run", "-d", "--name", name, "-p", "127.0.0.1::5000",
		"-v", auth+":/auth",
		"-e", "REGISTRY_AUTH=htpasswd",
		"-e", "REGISTRY_AUTH_HTPASSWD_REALM=picklr",
		"-e", "REGISTRY_AUTH_HTPASSWD_PATH=/auth/htpasswd",
		"registry:2")
	require.NoError(t, err, out)
	t.Cleanup(func() { _, _ = docker("rm", "-f", name) })
	out, err = docker("port", name, "5000/tcp")
	require.NoError(t, err, out)
	port := strings.TrimSpace(strings.Split(out, "\n")[0])
	port = port[strings.LastIndex(port, ":")+1:]
	registry := "localhost:" + port
	image := registry + "/picklr-e2e/alpine:auth"

	// Push the image with a CLI login of its own, then forget it.
	cfgDir := t.TempDir()
	login := exec.Command("docker", "--config", cfgDir, "login", registry, "-u", "picklr", "--password-stdin")
	login.Stdin = strings.NewReader("picklr-pass")
	var loginOut []byte
	for i := 0; i < 20; i++ { // the registry takes a moment to listen
		if loginOut, err = login.CombinedOutput(); err == nil {
			break
		}
		time.Sleep(500 * time.Millisecond)
		login = exec.Command("docker", "--config", cfgDir, "login", registry, "-u", "picklr", "--password-stdin")
		login.Stdin = strings.NewReader("picklr-pass")
	}
	require.NoError(t, err, string(loginOut))
	out, err = docker("tag", "alpine:3.20", image)
	require.NoError(t, err, out)
	out, err = docker("--config", cfgDir, "push", image)
	require.NoError(t, err, out)
	removeImage := func() { _, _ = docker("rmi", "-f", image) }
	removeImage()
	t.Cleanup(removeImage)

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(registryImageConfig, "", image))
	out, err = run(t, dir, "apply", "--auto-approve")
	require.Error(t, err, "pull without credentials must fail: %s", out)
	assert.Contains(t, out, "no basic auth credentials", out)

	creds := fmt.Sprintf(`  registryAuth {
    [%q] { username = "picklr"; password = "picklr-pass" }
  }`, registry)
	writeConfig(t, dir, fmt.Sprintf(registryImageConfig, creds, image))
	out = mustRun(t, dir, "plan", "--json")
	assert.NotContains(t, out, "picklr-pass", "plan JSON masks the password")
	out, err = run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	_, ok := dockerInspect(t, "image", image, "{{.Id}}")
	assert.True(t, ok, "image pulled with the configured credentials")

	out = mustRun(t, dir, "show", "--json")
	assert.NotContains(t, out, "picklr-pass", "state JSON masks the password")
	assert.Contains(t, out, "registryUsername:"+registry)

	out, err = run(t, dir, "destroy", "--auto-approve")
	require.NoError(t, err, out)
}
