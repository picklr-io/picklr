package compose

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestExtends(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "common"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "common", "base.yaml"), []byte(`
services:
  app:
    image: "myapp:${TAG:-1}"
    environment: {LOG: info, MODE: base}
    restart: always
`), 0o644))
	main := filepath.Join(dir, "compose.yaml")
	require.NoError(t, os.WriteFile(main, []byte(`
name: ext
services:
  base:
    image: busybox
    labels: {team: core}
    command: sleep 1
  worker:
    extends: base
    command: sleep 2
    labels: {role: worker}
  api:
    extends: {file: common/base.yaml, service: app}
    environment: {MODE: api}
`), 0o644))
	p, err := LoadFiles([]string{main}, Options{Env: map[string]string{"TAG": "2"}})
	require.NoError(t, err)
	out := Render(p, "picklr:/Config.pkl")
	assert.Equal(t, []string{"ext-api-1", "ext-base-1", "ext-worker-1"}, names(p.Containers))
	worker := out[strings.Index(out, `["ext-worker-1"]`):]
	for _, want := range []string{`image = "busybox"`, "\"sleep\"\n        \"2\"", `["team"] = "core"`, `["role"] = "worker"`} {
		assert.Contains(t, worker, want)
	}
	api := out[strings.Index(out, `["ext-api-1"]`):strings.Index(out, `["ext-base-1"]`)]
	for _, want := range []string{`image = "myapp:2"`, `["LOG"] = "info"`, `["MODE"] = "api"`, `restart = "always"`} {
		assert.Contains(t, api, want)
	}
	assert.NotContains(t, strings.Join(p.Warnings, "\n"), "extends")
}

func TestExtends_Errors(t *testing.T) {
	look := func(string) (string, bool) { return "", false }
	_, err := Convert([]byte("services:\n  a: {extends: b, image: x}\n  b: {extends: a}\n"), "x", look)
	assert.ErrorContains(t, err, "extends loops")
	_, err = Convert([]byte("services:\n  a: {extends: missing, image: x}\n"), "x", look)
	assert.ErrorContains(t, err, "no such service")
}

func TestConfigs(t *testing.T) {
	p, out := convert(t, `
services:
  web:
    image: nginx
    volumes: ["data:/data"]
    configs: [nginx_conf, {source: site, target: /etc/nginx/conf.d/site.conf}, inline]
configs:
  nginx_conf: {file: ./nginx.conf}
  site: {file: ./site.conf}
  inline: {content: "x"}
volumes:
  data: {}
`, nil)
	assert.Contains(t, out, "type = \"bind\"\n          source = \"./nginx.conf\"\n          target = \"/nginx_conf\"\n          readOnly = true")
	assert.Contains(t, out, "source = \"./site.conf\"\n          target = \"/etc/nginx/conf.d/site.conf\"")
	assert.Contains(t, out, `source = "ptr://docker_volume/myapp_data/name"`)
	warnings := strings.Join(p.Warnings, "\n")
	assert.Contains(t, warnings, "configs.inline (only file configs are converted)")
	assert.Contains(t, warnings, "services.web.configs inline (not a file config)")
}
