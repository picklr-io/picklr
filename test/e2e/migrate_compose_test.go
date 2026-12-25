package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const composeSample = `name: shop
services:
  web:
    image: "nginx:${NGINX_TAG:-1.27-alpine}"
    ports: ["${WEB_PORT}:80", "127.0.0.1:8443:443"]
    volumes: ["./html:/usr/share/nginx/html:ro", "cache:/var/cache/nginx"]
    networks:
      front: {}
      back: {aliases: [www]}
    depends_on: [db]
    restart: unless-stopped
  db:
    image: redis:7-alpine
    command: redis-server --appendonly yes
    networks: [back]
    volumes: ["data:/data"]
    oom_score_adj: 100
networks:
  front: {}
  back: {internal: true}
volumes:
  cache: {}
  data: {labels: {backup: daily}}
`

// TestMigrateFromCompose checks that a converted Compose file validates, and
// that the command refuses to overwrite main.pkl without --force.
func TestMigrateFromCompose(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "compose.yaml"), []byte(composeSample), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".env"), []byte("WEB_PORT=8080\n"), 0o644))

	out, err := run(t, dir, "migrate-from-compose")
	require.NoError(t, err, out)
	assert.Contains(t, out, "Wrote main.pkl: 2 containers, 2 networks, 2 volumes")
	assert.Contains(t, out, "services.db.oom_score_adj")

	out, err = run(t, dir, "validate")
	require.NoError(t, err, out)

	_, err = run(t, dir, "migrate-from-compose")
	assert.Error(t, err, "main.pkl exists")

	out, err = run(t, dir, "migrate-from-compose", "--stdout", "--json")
	require.NoError(t, err, out)
	var res struct {
		Project    string   `json:"project"`
		Containers []string `json:"containers"`
		Warnings   []string `json:"warnings"`
		Config     string   `json:"config"`
	}
	require.NoError(t, json.Unmarshal([]byte(out), &res), out)
	assert.Equal(t, "shop", res.Project)
	assert.Equal(t, []string{"shop-db-1", "shop-web-1"}, res.Containers)
	assert.Contains(t, res.Config, "hostPort = 8080")
}

// TestMigrateFromCompose_Override checks that compose.override.yaml is merged
// by default, that named files replace the defaults, and COMPOSE_FILE.
func TestMigrateFromCompose_Override(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644))
	}
	write("compose.yaml", "name: ovr\nservices:\n  web:\n    image: nginx:1.26\n")
	write("compose.override.yaml", "services:\n  web:\n    image: nginx:1.27\n  extra:\n    image: redis:7\n")
	write("compose.prod.yaml", "services:\n  web:\n    image: nginx:1.27-alpine\n")

	out, err := run(t, dir, "migrate-from-compose", "--stdout")
	require.NoError(t, err, out)
	assert.Contains(t, out, `image = "nginx:1.27"`)
	assert.Contains(t, out, `["ovr-extra-1"]`)

	out, err = run(t, dir, "migrate-from-compose", "--stdout", "compose.yaml", "compose.prod.yaml")
	require.NoError(t, err, out)
	assert.Contains(t, out, `image = "nginx:1.27-alpine"`)
	assert.NotContains(t, out, "ovr-extra-1", "named files don't load the override")

	out, err = runEnv(t, dir, []string{"COMPOSE_FILE=compose.yaml:compose.prod.yaml"}, "migrate-from-compose", "--stdout")
	require.NoError(t, err, out)
	assert.Contains(t, out, `image = "nginx:1.27-alpine"`)

	require.NoError(t, os.WriteFile(filepath.Join(dir, "main.pkl"), nil, 0o644))
	out, err = run(t, dir, "migrate-from-compose", "--force")
	require.NoError(t, err, out)
	assert.Contains(t, out, "from compose.yaml, compose.override.yaml")
	out, err = run(t, dir, "validate")
	require.NoError(t, err, out)
}

// TestMigrateFromCompose_Profiles checks --profile and COMPOSE_PROFILES.
func TestMigrateFromCompose_Profiles(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "compose.yaml"), []byte(
		"name: prof\nservices:\n  web: {image: nginx}\n  debug: {image: busybox, profiles: [debug]}\n"), 0o644))

	out, err := run(t, dir, "migrate-from-compose")
	require.NoError(t, err, out)
	assert.Contains(t, out, "1 containers")
	assert.Contains(t, out, "Left out (no active profile; use --profile): debug")

	out, err = run(t, dir, "migrate-from-compose", "--stdout", "--profile", "debug")
	require.NoError(t, err, out)
	assert.Contains(t, out, `["prof-debug-1"]`)

	out, err = runEnv(t, dir, []string{"COMPOSE_PROFILES=debug"}, "migrate-from-compose", "--stdout")
	require.NoError(t, err, out)
	assert.Contains(t, out, `["prof-debug-1"]`)
}
