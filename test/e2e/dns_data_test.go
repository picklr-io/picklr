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

// TestDNSRecordSchemas validates a configuration using every dns data
// source class (no lookups: validate doesn't read data sources).
func TestDNSRecordSchemas(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, `amends "picklr:/Config.pkl"
import "picklr:/dns/Dns.pkl"

data {
  new Dns.ARecord { name = "a"; host = "example.com" }
  new Dns.AaaaRecord { name = "aaaa"; host = "example.com" }
  new Dns.TxtRecordSet { name = "txt"; host = "example.com" }
  new Dns.CnameRecord { name = "cname"; host = "www.example.com" }
  new Dns.MxRecordSet { name = "mx"; host = "example.com" }
  new Dns.NsRecordSet { name = "ns"; host = "example.com" }
  new Dns.SrvRecordSet { name = "srv"; service = "sip"; proto = "tcp"; domain = "example.com" }
}
`)
	out, err := run(t, dir, "validate")
	require.NoError(t, err, out)
}
