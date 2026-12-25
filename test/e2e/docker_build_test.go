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

const dockerBuildConfig = `amends "picklr:/Config.pkl"

docker {
  images {
    ["picklr-e2e-build:latest"] { buildContext = %q }
  }
}
`

// TestDockerBuildFailure checks that a failing Dockerfile step fails the
// apply with the daemon's error and the output before it, and records
// nothing.
func TestDockerBuildFailure(t *testing.T) {
	if !dockerAvailable() {
		t.Skip("no Docker daemon available")
	}
	if err := exec.Command("docker", "image", "inspect", "alpine:3.20").Run(); err != nil {
		if out, err := exec.Command("docker", "pull", "alpine:3.20").CombinedOutput(); err != nil {
			t.Skipf("cannot pull alpine:3.20: %s", out)
		}
	}
	cleanup := func() { _ = exec.Command("docker", "rmi", "-f", "picklr-e2e-build:latest").Run() }
	cleanup()
	t.Cleanup(cleanup)

	dir := t.TempDir()
	ctx := filepath.Join(dir, "app")
	require.NoError(t, os.MkdirAll(ctx, 0o755))
	dockerfile := filepath.Join(ctx, "Dockerfile")
	require.NoError(t, os.WriteFile(dockerfile, []byte("FROM alpine:3.20\nRUN echo picklr-build-step && exit 3\n"), 0o644))
	writeConfig(t, dir, fmt.Sprintf(dockerBuildConfig, ctx))

	out, err := run(t, dir, "apply", "--auto-approve")
	require.Error(t, err, out)
	assert.Contains(t, out, "non-zero code: 3")
	assert.Contains(t, out, "picklr-build-step", "build output before the failure")
	state, _ := os.ReadFile(filepath.Join(dir, ".picklr", "state.pkl"))
	assert.NotContains(t, string(state), "docker_image", "a failed build records nothing")

	require.NoError(t, os.WriteFile(dockerfile, []byte("FROM alpine:3.20\nRUN echo ok\n"), 0o644))
	out, err = run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	_, ok := dockerInspect(t, "image", "picklr-e2e-build:latest", "{{.Id}}")
	assert.True(t, ok, "image built")
	out, err = run(t, dir, "destroy", "--auto-approve")
	require.NoError(t, err, out)
}

const dockerBuildSettingsConfig = `amends "picklr:/Config.pkl"

docker {
  images {
    ["picklr-e2e-build:settings"] {
      buildContext = %q
      buildArgs { ["GREETING"] = "hello" }
      labels { ["io.picklr.test"] = "yes" }
      target = "final"
    }
  }
}
`

// TestDockerBuildSettings checks build args, labels and target, and that
// the image is rebuilt when a file of its context changes but not when an
// ignored one does.
func TestDockerBuildSettings(t *testing.T) {
	if !dockerAvailable() {
		t.Skip("no Docker daemon available")
	}
	if err := exec.Command("docker", "image", "inspect", "alpine:3.20").Run(); err != nil {
		if out, err := exec.Command("docker", "pull", "alpine:3.20").CombinedOutput(); err != nil {
			t.Skipf("cannot pull alpine:3.20: %s", out)
		}
	}
	const image = "picklr-e2e-build:settings"
	cleanup := func() { _ = exec.Command("docker", "rmi", "-f", image).Run() }
	cleanup()
	t.Cleanup(cleanup)

	dir := t.TempDir()
	ctx := filepath.Join(dir, "app")
	require.NoError(t, os.MkdirAll(ctx, 0o755))
	write := func(name, content string) {
		require.NoError(t, os.WriteFile(filepath.Join(ctx, name), []byte(content), 0o644))
	}
	write("Dockerfile", `FROM alpine:3.20 AS final
ARG GREETING
COPY app.txt /app.txt
RUN test "$GREETING" = hello && echo "$GREETING" > /greeting
FROM alpine:3.20 AS other
RUN exit 1
`)
	write("app.txt", "v1")
	write(".dockerignore", "*.log\n")
	write("debug.log", "one")
	writeConfig(t, dir, fmt.Sprintf(dockerBuildSettingsConfig, ctx))

	out, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	label, ok := dockerInspect(t, "image", image, `{{index .Config.Labels "io.picklr.test"}}`)
	require.True(t, ok)
	assert.Equal(t, "yes", label)
	firstID, _ := dockerInspect(t, "image", image, "{{.Id}}")

	write("debug.log", "two")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes", "an ignored file doesn't rebuild")

	write("app.txt", "v2")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "will be replaced", out)
	assert.Contains(t, out, "contents changed, forces replacement")
	out, err = run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	secondID, _ := dockerInspect(t, "image", image, "{{.Id}}")
	assert.NotEqual(t, firstID, secondID, "image rebuilt")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	out, err = run(t, dir, "destroy", "--auto-approve")
	require.NoError(t, err, out)
}

const dockerKeepConfig = `amends "picklr:/Config.pkl"

docker {
  images {
    ["picklr-e2e-build:keep"] {
      buildContext = %q
      keepLocally = %t
    }
  }
}
`

// TestDockerImageKeepLocally checks that keepLocally leaves the image on
// destroy, and that switching it is an in-place update.
func TestDockerImageKeepLocally(t *testing.T) {
	if !dockerAvailable() {
		t.Skip("no Docker daemon available")
	}
	if err := exec.Command("docker", "image", "inspect", "alpine:3.20").Run(); err != nil {
		if out, err := exec.Command("docker", "pull", "alpine:3.20").CombinedOutput(); err != nil {
			t.Skipf("cannot pull alpine:3.20: %s", out)
		}
	}
	const image = "picklr-e2e-build:keep"
	cleanup := func() { _ = exec.Command("docker", "rmi", "-f", image).Run() }
	cleanup()
	t.Cleanup(cleanup)

	dir := t.TempDir()
	ctx := filepath.Join(dir, "app")
	require.NoError(t, os.MkdirAll(ctx, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(ctx, "Dockerfile"), []byte("FROM alpine:3.20\nLABEL picklr=keep\n"), 0o644))

	writeConfig(t, dir, fmt.Sprintf(dockerKeepConfig, ctx, true))
	out, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	out, err = run(t, dir, "destroy", "--auto-approve")
	require.NoError(t, err, out)
	_, ok := dockerInspect(t, "image", image, "{{.Id}}")
	assert.True(t, ok, "keepLocally leaves the image")

	out, err = run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	writeConfig(t, dir, fmt.Sprintf(dockerKeepConfig, ctx, false))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "will be updated in-place", out)
	out, err = run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	out, err = run(t, dir, "destroy", "--auto-approve")
	require.NoError(t, err, out)
	_, ok = dockerInspect(t, "image", image, "{{.Id}}")
	assert.False(t, ok, "without keepLocally destroy removes the image")
}
