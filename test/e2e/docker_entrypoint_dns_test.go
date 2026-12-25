package e2e

import (
	"os/exec"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const containerEntrypointConfig = `amends "picklr:/Config.pkl"

docker {
  containers {
    ["picklr-e2e-entry"] {
      image = "alpine:3.20"
      entrypoint { "/bin/sh"; "-c" }
      command { "echo picklr-entrypoint && sleep 300" }
      hostname = "picklr-host"
      dns { "1.1.1.1" }
      dnsSearch { "picklr.test" }
      extraHosts { ["db.internal"] = "10.20.30.40" }
    }
  }
}
`

// TestContainerEntrypointAndDNS checks the entrypoint, hostname, DNS
// settings and extra hosts, and that a refreshed plan is clean.
func TestContainerEntrypointAndDNS(t *testing.T) {
	requireAlpine(t)
	cleanup := func() { _ = exec.Command("docker", "rm", "-f", "picklr-e2e-entry").Run() }
	cleanup()
	t.Cleanup(cleanup)

	dir := t.TempDir()
	writeConfig(t, dir, containerEntrypointConfig)
	out, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)

	exec1 := func(args ...string) string {
		b, err := exec.Command("docker", append([]string{"exec", "picklr-e2e-entry"}, args...)...).CombinedOutput()
		require.NoError(t, err, string(b))
		return string(b)
	}
	assert.Equal(t, "picklr-host\n", exec1("hostname"))
	assert.Contains(t, exec1("cat", "/etc/hosts"), "10.20.30.40\tdb.internal")
	resolv := exec1("cat", "/etc/resolv.conf")
	assert.Contains(t, resolv, "nameserver 1.1.1.1")
	assert.Contains(t, resolv, "search picklr.test")
	logs, err := exec.Command("docker", "logs", "picklr-e2e-entry").CombinedOutput()
	require.NoError(t, err)
	assert.Contains(t, string(logs), "picklr-entrypoint")

	out, err = run(t, dir, "plan", "--refresh")
	require.NoError(t, err, out)
	assert.Contains(t, out, "No changes")
}
