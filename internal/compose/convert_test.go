package compose

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func convert(t *testing.T, yml string, env map[string]string) (*Project, string) {
	t.Helper()
	p, err := Convert([]byte(yml), "My App", func(k string) (string, bool) { v, ok := env[k]; return v, ok })
	require.NoError(t, err)
	return p, Render(p, "picklr:/Config.pkl")
}

func TestConvert_ServicesNetworksVolumes(t *testing.T) {
	p, out := convert(t, `
services:
  web:
    image: "nginx:${TAG:-1.27}"
    container_name: web
    command: ["nginx", "-g", "daemon off;"]
    ports: ["8080:80", "127.0.0.1:5353:53/udp", "9000-9001:9000-9001", "3000", {target: 22, published: "2222", host_ip: "0.0.0.0"}]
    environment: {A: "1", B: "${MISSING}"}
    volumes: ["./html:/usr/share/nginx/html:ro", "data:/data", "/anon", {type: tmpfs, target: /tmp, tmpfs: {size: 64m}}]
    networks:
      front: {aliases: [www, site]}
      back: {}
    restart: on-failure:3
    depends_on: {db: {condition: service_healthy}}
  db:
    image: postgres:16
    command: postgres -c 'shared_buffers=256MB'
    environment: ["POSTGRES_PASSWORD=x"]
  sidecar:
    image: alpine
    network_mode: "service:web"
networks:
  front: {}
  back: {name: custom-back, internal: true}
  shared: {external: true, name: corp-net}
volumes:
  data: {labels: {keep: "yes"}}
`, map[string]string{})

	assert.Equal(t, "myapp", p.Name, "the default project name is normalized")
	assert.Equal(t, []string{"custom-back", "myapp_default", "myapp_front"}, names(p.Networks))
	assert.Equal(t, []string{"myapp_data", "myapp_web_anon"}, names(p.Volumes))
	assert.Equal(t, []string{"myapp-db-1", "myapp-sidecar-1", "web"}, names(p.Containers))

	for _, want := range []string{
		`image = "nginx:1.27"`,
		`"daemon off;"`,
		`"shared_buffers=256MB"`,
		"containerPort = 80\n          hostPort = 8080",
		"containerPort = 53\n          hostPort = 5353\n          protocol = \"udp\"\n          hostIp = \"127.0.0.1\"",
		"containerPort = 9001\n          hostPort = 9001",
		"containerPort = 3000\n        }",
		"containerPort = 22\n          hostPort = 2222\n          hostIp = \"0.0.0.0\"",
		`["B"] = ""`,
		`["POSTGRES_PASSWORD"] = "x"`,
		`source = "ptr://docker_volume/myapp_data/name"`,
		"type = \"tmpfs\"\n          target = \"/tmp\"\n          tmpfsSize = 64.mib",
		`"ptr://docker_network/custom-back/name"`,
		`"ptr://docker_network/myapp_default/name"`,
		"networkAliases {\n        \"www\"\n        \"site\"",
		`restart = "on-failure"`,
		`"docker_container.myapp-db-1"`,
		`networkMode = "container:web"`,
		"dependsOn {\n        \"docker_container.web\"",
		"internal = true",
	} {
		assert.Contains(t, out, want)
	}
	for _, w := range []string{"variable MISSING is not set", "anonymous volume at /anon", "restart retry count"} {
		assert.True(t, strings.Contains(strings.Join(p.Warnings, "\n"), w), w)
	}
	assert.NotContains(t, out, "corp-net", "an unused external network isn't created")
}

func TestConvert_ExternalAndUndeclared(t *testing.T) {
	_, out := convert(t, `
services:
  app:
    image: alpine
    networks: [shared]
    volumes: ["old:/old", "ext:/ext"]
networks:
  shared: {external: true, name: corp-net}
volumes:
  ext: {external: true}
`, nil)
	assert.Contains(t, out, "networks {\n        \"corp-net\"\n      }", "external networks are used by name")
	assert.Contains(t, out, `source = "ext"`)
	assert.Contains(t, out, `source = "old"`)
	assert.NotContains(t, out, "volumes {", "external volumes aren't created")
}

func TestConvert_Errors(t *testing.T) {
	_, err := Convert([]byte("services: {}"), "x", func(string) (string, bool) { return "", false })
	assert.ErrorContains(t, err, "no services")
	_, err = Convert([]byte(":"), "x", func(string) (string, bool) { return "", false })
	assert.Error(t, err)
}

func TestInterpolate(t *testing.T) {
	env := map[string]string{"A": "1", "E": ""}
	look := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	for in, want := range map[string]string{
		"$A ${A}":          "1 1",
		"${E:-d} ${E-d}":   "d ",
		"${U:-d} ${U-d}":   "d d",
		"${A:+set} ${U+x}": "set ",
		"$$A cost $5":      "$A cost $5",
	} {
		got, _ := Interpolate(in, look)
		assert.Equal(t, want, got, in)
	}
	_, missing := Interpolate("${U} $V ${W:?required}", look)
	assert.Equal(t, []string{"U", "V", "W"}, missing)
}

func TestShellSplitAndQuote(t *testing.T) {
	assert.Equal(t, []string{"sh", "-c", "echo 'hi' \"there\"", "a b"}, shellSplit(`sh -c "echo 'hi' \"there\"" a\ b`))
	assert.Equal(t, `"a\"b\\c\n\\(x)"`, Quote("a\"b\\c\n\\(x)"))
}

func names(entries []Named) []string {
	var out []string
	for _, e := range entries {
		out = append(out, e.Name)
	}
	return out
}
