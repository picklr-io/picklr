package e2e

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestDockerContainerData reads a container Picklr doesn't manage, and
// passes its address and published port to a managed one.
func TestDockerContainerData(t *testing.T) {
	requireAlpine(t)
	const other, net = "picklr-e2e-unmanaged", "picklr-e2e-data-net"
	cleanup := func() {
		_ = exec.Command("docker", "rm", "-f", other, "picklr-e2e-client").Run()
		_ = exec.Command("docker", "network", "rm", net).Run()
	}
	cleanup()
	t.Cleanup(cleanup)
	out, err := exec.Command("docker", "network", "create", "--subnet", "172.30.9.0/24", net).CombinedOutput()
	require.NoError(t, err, string(out))
	out, err = exec.Command("docker", "run", "-d", "--name", other, "--network", net, "--ip", "172.30.9.20",
		"-p", "127.0.0.1::80", "-l", "team=db", "alpine:3.20", "sleep", "300").CombinedOutput()
	require.NoError(t, err, string(out))
	port, err := exec.Command("docker", "port", other, "80/tcp").Output()
	require.NoError(t, err)
	hostPort := strings.TrimSpace(strings.Split(string(port), "\n")[0])
	hostPort = hostPort[strings.LastIndex(hostPort, ":")+1:]

	dir := t.TempDir()
	writeConfig(t, dir, `amends "picklr:/Config.pkl"
import "picklr:/docker/Data.pkl"

local db = new Data.Container { name = "db"; container = "picklr-e2e-unmanaged" }
data { db }

docker {
  containers {
    ["picklr-e2e-client"] {
      image = "alpine:3.20"
      command { "sleep"; "300" }
      env {
        ["DB_ADDR"] = db.output("ip_addresses[\"picklr-e2e-data-net\"]")
        ["DB_PORT"] = db.output("published_ports[\"80/tcp\"]")
      }
    }
  }
}
outputs {
  ["team"] = db.output("labels.team")
  ["running"] = db.output("running")
}
`)
	out2, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out2)
	env, ok := dockerInspect(t, "container", "picklr-e2e-client", "{{range .Config.Env}}{{println .}}{{end}}")
	require.True(t, ok)
	assert.Contains(t, env, "DB_ADDR=172.30.9.20\n")
	assert.Contains(t, env, "DB_PORT="+hostPort+"\n")
	out2 = mustRun(t, dir, "output", "--json")
	assert.Contains(t, out2, `"team": "db"`)
	assert.Contains(t, out2, `"running": true`)
	out2 = mustRun(t, dir, "plan")
	assert.Contains(t, out2, "No changes", out2)
}
