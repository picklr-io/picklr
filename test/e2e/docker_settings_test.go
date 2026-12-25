package e2e

import (
	"fmt"
	"os"
	"os/exec"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const dockerHostConfig = `amends "picklr:/Config.pkl"

docker {
  host = %q
  volumes {
    ["picklr-e2e-host-vol"] {}
  }
}
`

// TestDockerSettings checks that the docker block's host is used and saved
// in state, so destroy reaches the same daemon even when DOCKER_HOST
// points elsewhere.
func TestDockerSettings(t *testing.T) {
	if !dockerAvailable() {
		t.Skip("no Docker daemon available")
	}
	host := os.Getenv("DOCKER_HOST")
	if host == "" {
		host = "unix:///var/run/docker.sock"
	}
	if _, err := os.Stat("/var/run/docker.sock"); err != nil && os.Getenv("DOCKER_HOST") == "" {
		t.Skip("no Docker socket at /var/run/docker.sock")
	}
	cleanup := func() { _ = exec.Command("docker", "volume", "rm", "picklr-e2e-host-vol").Run() }
	cleanup()
	t.Cleanup(cleanup)

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(dockerHostConfig, host))
	// A wrong DOCKER_HOST is overridden by the configuration.
	wrongHost := []string{"DOCKER_HOST=tcp://127.0.0.1:1"}
	out, err := runEnv(t, dir, wrongHost, "apply", "--auto-approve")
	require.NoError(t, err, out)
	_, ok := dockerInspect(t, "volume", "picklr-e2e-host-vol", "{{.Name}}")
	assert.True(t, ok, "volume created on the configured daemon")

	state, err := os.ReadFile(dir + "/.picklr/state.pkl")
	require.NoError(t, err)
	assert.Contains(t, string(state), fmt.Sprintf(`["host"] = %q`, host))

	out, err = runEnv(t, dir, wrongHost, "destroy", "--auto-approve")
	require.NoError(t, err, out)
	_, ok = dockerInspect(t, "volume", "picklr-e2e-host-vol", "{{.Name}}")
	assert.False(t, ok, "volume destroyed")

	// An unreachable host fails with its address.
	writeConfig(t, dir, fmt.Sprintf(dockerHostConfig, "tcp://127.0.0.1:1"))
	out, err = run(t, dir, "apply", "--auto-approve")
	require.Error(t, err, out)
	assert.Contains(t, out, "127.0.0.1:1")
}

const dockerAliasConfig = `amends "picklr:/Config.pkl"

docker {
  providerAliases {
    ["local"] { host = %q }
  }
  volumes {
    ["picklr-e2e-alias-vol"] { providerAlias = "local" }
  }
}
`

// TestDockerAliases checks that a Docker alias manages its resources with
// its own settings.
func TestDockerAliases(t *testing.T) {
	if !dockerAvailable() {
		t.Skip("no Docker daemon available")
	}
	host := os.Getenv("DOCKER_HOST")
	if host == "" {
		host = "unix:///var/run/docker.sock"
	}
	cleanup := func() { _ = exec.Command("docker", "volume", "rm", "picklr-e2e-alias-vol").Run() }
	cleanup()
	t.Cleanup(cleanup)

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(dockerAliasConfig, host))
	// The provider's own configuration points nowhere; the alias works.
	wrongHost := []string{"DOCKER_HOST=tcp://127.0.0.1:1"}
	out, err := runEnv(t, dir, wrongHost, "apply", "--auto-approve")
	require.NoError(t, err, out)
	_, ok := dockerInspect(t, "volume", "picklr-e2e-alias-vol", "{{.Name}}")
	assert.True(t, ok, "volume created through the alias")

	state, err := os.ReadFile(dir + "/.picklr/state.pkl")
	require.NoError(t, err)
	assert.Contains(t, string(state), `provider = "docker.local"`)

	out = mustRun(t, dir, "providers")
	assert.Contains(t, out, "docker.local (alias of docker)")

	out, err = runEnv(t, dir, wrongHost, "destroy", "--auto-approve")
	require.NoError(t, err, out)
	_, ok = dockerInspect(t, "volume", "picklr-e2e-alias-vol", "{{.Name}}")
	assert.False(t, ok, "volume destroyed")

	writeConfig(t, dir, `amends "picklr:/Config.pkl"

docker {
  volumes { ["v"] { providerAlias = "missing" } }
}
`)
	out, err = run(t, dir, "validate")
	require.Error(t, err, out)
	assert.Contains(t, out, `docker { providerAliases { ["missing"] { ... } } }`)
}
