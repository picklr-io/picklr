package e2e

import (
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// dockerAvailable reports whether a Docker daemon answers.
func dockerAvailable() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, "docker", "info").Run() == nil
}

func dockerInspect(t *testing.T, kind, name, format string) (string, bool) {
	t.Helper()
	out, err := exec.Command("docker", kind, "inspect", "--format", format, name).CombinedOutput()
	if err != nil {
		return "", false
	}
	return strings.TrimSpace(string(out)), true
}

const dockerConfig = `amends "picklr:/Config.pkl"

docker {
  networks {
    ["picklr-e2e-net"] { driver = "bridge" }
  }
  volumes {
    ["picklr-e2e-vol"] {}
  }
  containers {
    ["picklr-e2e-app"] {
      image = "alpine:3.20"
      command { "sleep"; "300" }
      env { ["GREETING"] = "%s" }
      labels { ["team"] = "e2e" }
      ports { ["18089"] = 80 }
      restart = "RESTART"
      workingDir = "/data"
      networks { "picklr-e2e-net" }
      volumes { "picklr-e2e-vol:/data" }
    }
  }
}
`

// dockerConf is dockerConfig with the container's greeting and restart policy.
func dockerConf(greeting, restart string) string {
	return strings.NewReplacer("%s", greeting, "RESTART", restart).Replace(dockerConfig)
}

func TestLifecycle_Docker(t *testing.T) {
	if !dockerAvailable() {
		t.Skip("no Docker daemon available")
	}
	cleanup := func() {
		_ = exec.Command("docker", "rm", "-f", "picklr-e2e-app").Run()
		_ = exec.Command("docker", "network", "rm", "picklr-e2e-net").Run()
		_ = exec.Command("docker", "volume", "rm", "picklr-e2e-vol").Run()
	}
	cleanup()
	t.Cleanup(cleanup)

	dir := t.TempDir()
	writeConfig(t, dir, dockerConf("hello", "unless-stopped"))

	out := mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "Resources: 3 added")

	running, ok := dockerInspect(t, "container", "picklr-e2e-app", "{{.State.Running}}")
	assert.True(t, ok, "container exists")
	assert.Equal(t, "true", running)
	_, ok = dockerInspect(t, "network", "picklr-e2e-net", "{{.Name}}")
	assert.True(t, ok, "network exists")
	_, ok = dockerInspect(t, "volume", "picklr-e2e-vol", "{{.Name}}")
	assert.True(t, ok, "volume exists")

	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// Refresh reads every attribute back without reporting drift.
	out = mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	assert.Contains(t, out, "0 drifted, 0 deleted")

	// A change made outside Picklr is drift: refresh reports it and the next
	// apply restores the configuration. The restart policy changes in place,
	// keeping the container.
	id, _ := dockerInspect(t, "container", "picklr-e2e-app", "{{.Id}}")
	require.NoError(t, exec.Command("docker", "update", "--restart=always", "picklr-e2e-app").Run())
	out = mustRun(t, dir, "refresh")
	assert.Contains(t, out, "docker_container.picklr-e2e-app: DRIFTED")
	assert.Contains(t, out, `restart: "unless-stopped" -> "always"`)
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "docker_container.picklr-e2e-app will be updated in-place")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	policy, _ := dockerInspect(t, "container", "picklr-e2e-app", "{{.HostConfig.RestartPolicy.Name}}")
	assert.Equal(t, "unless-stopped", policy)
	sameID, _ := dockerInspect(t, "container", "picklr-e2e-app", "{{.Id}}")
	assert.Equal(t, id, sameID, "the container was updated, not replaced")
	out = mustRun(t, dir, "plan", "--refresh")
	assert.Contains(t, out, "No changes")

	// Changing the configured restart policy updates in place too.
	writeConfig(t, dir, dockerConf("hello", "on-failure"))
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	policy, _ = dockerInspect(t, "container", "picklr-e2e-app", "{{.HostConfig.RestartPolicy.Name}}")
	assert.Equal(t, "on-failure", policy)
	sameID, _ = dockerInspect(t, "container", "picklr-e2e-app", "{{.Id}}")
	assert.Equal(t, id, sameID)

	// Changing the container's environment replaces only the container.
	writeConfig(t, dir, dockerConf("bonjour", "on-failure"))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "Replace: 1")
	assert.Contains(t, out, "docker_container.picklr-e2e-app will be replaced")
	mustRun(t, dir, "apply", "--auto-approve")
	env, _ := dockerInspect(t, "container", "picklr-e2e-app", "{{range .Config.Env}}{{println .}}{{end}}")
	assert.Contains(t, env, "GREETING=bonjour")

	// Resources deleted outside of Picklr are noticed and recreated.
	cleanup()
	out = mustRun(t, dir, "refresh")
	for _, addr := range []string{"docker_container.picklr-e2e-app", "docker_network.picklr-e2e-net", "docker_volume.picklr-e2e-vol"} {
		assert.Contains(t, out, addr+": DELETED")
	}
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "Resources: 3 added")
	_, ok = dockerInspect(t, "network", "picklr-e2e-net", "{{.Name}}")
	assert.True(t, ok, "network recreated")
	_, ok = dockerInspect(t, "volume", "picklr-e2e-vol", "{{.Name}}")
	assert.True(t, ok, "volume recreated")

	out = mustRun(t, dir, "destroy", "--auto-approve")
	assert.Contains(t, out, "3 resources destroyed")
	_, ok = dockerInspect(t, "container", "picklr-e2e-app", "{{.Name}}")
	assert.False(t, ok, "container removed")
	_, ok = dockerInspect(t, "network", "picklr-e2e-net", "{{.Name}}")
	assert.False(t, ok, "network removed")
	_, ok = dockerInspect(t, "volume", "picklr-e2e-vol", "{{.Name}}")
	assert.False(t, ok, "volume removed")
}
