package e2e

import (
	"net"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/net/dns/dnsmessage"
)

// serveDNS answers A and TXT queries for one name over UDP.
func serveDNS(t *testing.T, name string, a [4]byte, txt string) string {
	t.Helper()
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { conn.Close() })
	go func() {
		buf := make([]byte, 1500)
		for {
			n, addr, err := conn.ReadFrom(buf)
			if err != nil {
				return
			}
			var m dnsmessage.Message
			if m.Unpack(buf[:n]) != nil || len(m.Questions) != 1 {
				continue
			}
			q := m.Questions[0]
			resp := dnsmessage.Message{Header: dnsmessage.Header{ID: m.ID, Response: true, Authoritative: true}, Questions: m.Questions}
			hdr := dnsmessage.ResourceHeader{Name: q.Name, Type: q.Type, Class: dnsmessage.ClassINET, TTL: 60}
			switch {
			case !strings.EqualFold(q.Name.String(), name):
				resp.RCode = dnsmessage.RCodeNameError
			case q.Type == dnsmessage.TypeA:
				resp.Answers = []dnsmessage.Resource{{Header: hdr, Body: &dnsmessage.AResource{A: a}}}
			case q.Type == dnsmessage.TypeTXT:
				resp.Answers = []dnsmessage.Resource{{Header: hdr, Body: &dnsmessage.TXTResource{TXT: []string{txt}}}}
			}
			if out, err := resp.Pack(); err == nil {
				conn.WriteTo(out, addr)
			}
		}
	}()
	return conn.LocalAddr().String()
}

// TestDNSServerSetting sends lookups to the server the dns block names.
func TestDNSServerSetting(t *testing.T) {
	addr := serveDNS(t, "app.picklr.test.", [4]byte{10, 1, 2, 3}, "release=42")
	dir := t.TempDir()
	writeConfig(t, dir, `amends "picklr:/Config.pkl"
import "picklr:/dns/Dns.pkl"

dns { server = "`+addr+`" }

local app = new Dns.ARecord { name = "app"; host = "app.picklr.test" }
local release = new Dns.TxtRecordSet { name = "release"; host = "app.picklr.test" }
data { app; release }
outputs {
  ["ip"] = app.output("addrs[0]")
  ["release"] = release.output("records[0]")
}
`)
	out, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	assert.Equal(t, "10.1.2.3", mustRun(t, dir, "output", "--raw", "ip"))
	assert.Equal(t, "release=42", mustRun(t, dir, "output", "--raw", "release"))

	writeConfig(t, dir, `amends "picklr:/Config.pkl"
import "picklr:/dns/Dns.pkl"

dns { server = "`+addr+`" }
data { new Dns.ARecord { name = "missing"; host = "missing.picklr.test" } }
`)
	out, err = run(t, dir, "plan")
	require.Error(t, err)
	assert.Contains(t, out, "no such host", out)
}
