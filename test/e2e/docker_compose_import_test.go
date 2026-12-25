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

const composeImportFile = `name: picklr-e2e-compose
services:
  web:
    image: alpine:3.20
    command: sleep 300
    networks: [front]
    volumes: ["data:/data"]
    restart: unless-stopped
  app:
    build: {context: ./app, args: {MSG: hello}}
    networks: [front]
    depends_on: [web]
networks:
  front: {}
volumes:
  data: {}
`

// TestMigrateFromCompose_Import brings a project up with docker compose,
// converts it with --import and checks that Picklr adopts every resource
// without changes, then manages them (an update in place, then destroy).
func TestMigrateFromCompose_Import(t *testing.T) {
	requireAlpine(t)
	if err := exec.Command("docker", "compose", "version").Run(); err != nil {
		t.Skip("docker compose is not installed")
	}
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "app"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "app", "Dockerfile"),
		[]byte("FROM alpine:3.20\nARG MSG\nRUN echo $MSG > /msg\nCMD [\"sleep\", \"300\"]\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "compose.yaml"), []byte(composeImportFile), 0o644))
	down := func() {
		cmd := exec.Command("docker", "compose", "down", "-v", "--rmi", "local")
		cmd.Dir = dir
		_ = cmd.Run()
	}
	t.Cleanup(down)
	up := exec.Command("docker", "compose", "up", "-d")
	up.Dir = dir
	out, err := up.CombinedOutput()
	require.NoError(t, err, string(out))

	got := mustRun(t, dir, "migrate-from-compose", "--import")
	assert.Contains(t, got, "5 existing resources will be imported")

	got = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, got, "0 added, 0 changed, 0 destroyed")
	got = mustRun(t, dir, "plan", "--refresh")
	assert.Contains(t, got, "No changes")

	conf, err := os.ReadFile(filepath.Join(dir, "main.pkl"))
	require.NoError(t, err)
	writeConfig(t, dir, strings.Replace(string(conf), `restart = "unless-stopped"`, `restart = "always"`, 1))
	got = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, got, "1 changed")
	policy, ok := dockerInspect(t, "container", "picklr-e2e-compose-web-1", "{{.HostConfig.RestartPolicy.Name}}")
	require.True(t, ok)
	assert.Equal(t, "always", strings.TrimSpace(policy))

	got = mustRun(t, dir, "destroy", "--auto-approve")
	assert.Contains(t, got, "5 resources destroyed")
	_, ok = dockerInspect(t, "container", "picklr-e2e-compose-web-1", "{{.Id}}")
	assert.False(t, ok)
}
