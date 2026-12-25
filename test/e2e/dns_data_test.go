package e2e

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestDNSData looks up localhost, which resolves without a network, and
// plans no changes on a second run.
func TestDNSData(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, `amends "picklr:/Config.pkl"
import "picklr:/dns/Dns.pkl"

local lo = new Dns.ARecord { name = "lo"; host = "localhost" }
data { lo }
outputs { ["lo"] = lo.output("addrs[0]") }
`)
	out, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	assert.Equal(t, "127.0.0.1", mustRun(t, dir, "output", "--raw", "lo"))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes", out)
}
