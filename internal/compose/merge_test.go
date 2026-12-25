package compose

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoadFiles_Merge(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(p, []byte(body), 0o644))
		return p
	}
	base := write("compose.yaml", `
name: shop
services:
  web:
    image: nginx:1.26
    command: ["nginx", "-g", "daemon off;"]
    environment: ["A=1", "B=2"]
    ports: ["8080:80"]
    volumes: ["./html:/usr/share/nginx/html:ro", "cache:/var/cache/nginx"]
    networks: [front]
    labels: {tier: web}
    healthcheck: {test: ["CMD", "true"], interval: 30s}
  db:
    image: postgres:16
volumes:
  cache: {}
networks:
  front: {}
`)
	override := write("compose.override.yaml", `
services:
  web:
    image: nginx:1.27
    command: nginx-debug -g 'daemon off;'
    environment: {B: "3", C: "4"}
    ports: ["8443:443", "8080:80"]
    volumes: ["./dev-html:/usr/share/nginx/html"]
    networks:
      back: {aliases: [www]}
    labels: ["env=dev"]
    healthcheck: {test: ["CMD", "false"]}
  cache:
    image: redis:7
networks:
  back: {internal: true}
`)
	assert.Equal(t, override, FindOverride(base))

	p, err := LoadFiles([]string{base, override}, Options{Env: map[string]string{}})
	require.NoError(t, err)
	out := Render(p, "picklr:/Config.pkl")
	assert.Equal(t, []string{"shop-cache-1", "shop-db-1", "shop-web-1"}, names(p.Containers))
	assert.Equal(t, []string{"shop_back", "shop_default", "shop_front"}, names(p.Networks))
	for _, want := range []string{
		`image = "nginx:1.27"`,
		"command {\n        \"nginx-debug\"\n        \"-g\"\n        \"daemon off;\"\n      }",
		`["A"] = "1"`, `["B"] = "3"`, `["C"] = "4"`,
		"hostPort = 8080", "hostPort = 8443",
		`source = "./dev-html"`, `source = "ptr://docker_volume/shop_cache/name"`,
		`"ptr://docker_network/shop_back/name"`, `"ptr://docker_network/shop_front/name"`,
		`"www"`, `["tier"] = "web"`, `["env"] = "dev"`,
		"test {\n          \"CMD\"\n          \"false\"\n        }", `interval = "30s"`,
		"internal = true",
	} {
		assert.Contains(t, out, want)
	}
	assert.Equal(t, 1, strings.Count(out, "hostPort = 8080"), "a port in both files is published once")
	assert.NotContains(t, out, `"./html"`, "the override's volume at the same target wins")
}

func TestMergeKeyed(t *testing.T) {
	got := mergeKeyed(
		[]any{"a:/x", map[string]any{"type": "bind", "source": "b", "target": "/y"}},
		[]any{map[string]any{"source": "c", "target": "/x"}, "d:/z"},
		volumeTarget)
	assert.Equal(t, []any{map[string]any{"source": "c", "target": "/x"}, map[string]any{"type": "bind", "source": "b", "target": "/y"}, "d:/z"}, got)
}
