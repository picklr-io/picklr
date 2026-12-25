package compose

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestReplicas(t *testing.T) {
	p, out := convert(t, `
services:
  web: {image: nginx, deploy: {replicas: 3}, ports: ["80"]}
  worker: {image: busybox, scale: 2, depends_on: [web]}
  fixed: {image: redis, container_name: cache, scale: 2}
  pinned: {image: nginx, scale: 2, ports: ["8080:80"]}
  side: {image: alpine, network_mode: "service:web"}
`, nil)
	assert.Equal(t, []string{"cache", "myapp-pinned-1", "myapp-pinned-2", "myapp-side-1",
		"myapp-web-1", "myapp-web-2", "myapp-web-3", "myapp-worker-1", "myapp-worker-2"}, names(p.Containers))
	worker := out[strings.Index(out, `["myapp-worker-1"]`):]
	for _, c := range []string{"myapp-web-1", "myapp-web-2", "myapp-web-3"} {
		assert.Contains(t, worker, `"docker_container.`+c+`"`, "a dependency on a scaled service waits for every replica")
	}
	assert.Contains(t, out, `networkMode = "container:myapp-web-1"`)
	warnings := strings.Join(p.Warnings, "\n")
	assert.Contains(t, warnings, "services.fixed has container_name and 2 replicas")
	assert.Contains(t, warnings, "services.pinned publishes fixed host ports on all 2 replicas")
	assert.NotContains(t, warnings, "services.web publishes", "ports without a host port are picked per container")
	assert.NotContains(t, warnings, "scale")
	assert.NotContains(t, warnings, "replicas \"")
}
