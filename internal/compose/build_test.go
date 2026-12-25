package compose

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestConvert_Build(t *testing.T) {
	p, out := convert(t, `
services:
  api:
    build: ./api
  worker:
    image: registry.example.com/worker:2
    build:
      context: ./worker
      dockerfile: Dockerfile.prod
      args: ["VERSION=2", "DEBUG=0"]
      target: runtime
      platforms: [linux/amd64]
      tags: [worker:latest]
      cache_from: [worker:cache]
      no_cache: true
      pull: true
      network: host
      extra_hosts: ["mirror.internal=10.0.0.5"]
      shm_size: 256m
      ssh: [default]
  remote:
    build: https://github.com/example/app.git
`, nil)
	assert.Equal(t, []string{"myapp-api", "registry.example.com/worker:2"}, names(p.Images))
	for _, want := range []string{
		"[\"myapp-api\"] {\n      buildContext = \"./api\"\n    }",
		`buildContext = "./worker"`, `dockerfile = "Dockerfile.prod"`,
		`["VERSION"] = "2"`, `target = "runtime"`, `platform = "linux/amd64"`, `"worker:latest"`,
		"image = \"myapp-api\"", `"docker_image.myapp-api"`,
		`"docker_image.registry.example.com/worker:2"`,
		`image = "myapp-remote"`,
		"noCache = true", "pull = true", `"worker:cache"`, `network = "host"`,
		`["mirror.internal"] = "10.0.0.5"`, "shmSize = 256.mib",
	} {
		assert.Contains(t, out, want)
	}
	warnings := strings.Join(p.Warnings, "\n")
	assert.Contains(t, warnings, "services.worker.build.ssh")
	assert.NotContains(t, warnings, "cache_from")
	assert.Contains(t, warnings, "services.remote.build.context https://github.com/example/app.git is remote")
}

func TestImportExisting(t *testing.T) {
	p, _ := convert(t, `
services:
  web: {image: nginx, volumes: ["data:/data"]}
volumes:
  data: {}
`, nil)
	existing := map[string]bool{"docker_container.myapp-web-1": true, "docker_network.myapp_default": true}
	p.ImportExisting(func(typ, name string) bool { return existing[typ+"."+name] })
	assert.Equal(t, []string{"docker_network.myapp_default", "docker_container.myapp-web-1"}, p.ImportAddresses())
	out := Render(p, "picklr:/Config.pkl")
	assert.Contains(t, out, "imports {\n  new {\n    to = \"docker_network.myapp_default\"\n    id = \"myapp_default\"")
}
