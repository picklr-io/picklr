package dns

import (
	"net"
	"strings"
	"testing"

	"golang.org/x/net/dns/dnsmessage"
)

// records are a test server's answers by type and lowercased FQDN.
type records map[dnsmessage.Type]map[string][]dnsmessage.ResourceBody

// serve answers DNS queries over UDP from recs and returns its address.
// Unknown names get NXDOMAIN.
func serve(t *testing.T, recs records) string {
	t.Helper()
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	go func() {
		buf := make([]byte, 1500)
		for {
			n, addr, err := conn.ReadFrom(buf)
			if err != nil {
				return
			}
			var m dnsmessage.Message
			if err := m.Unpack(buf[:n]); err != nil || len(m.Questions) != 1 {
				continue
			}
			q := m.Questions[0]
			resp := dnsmessage.Message{
				Header:    dnsmessage.Header{ID: m.ID, Response: true, Authoritative: true, RecursionAvailable: true},
				Questions: m.Questions,
			}
			name := strings.ToLower(q.Name.String())
			bodies, known := recs[q.Type][name]
			if !known && !hasName(recs, name) {
				resp.RCode = dnsmessage.RCodeNameError
			}
			for _, b := range bodies {
				resp.Answers = append(resp.Answers, dnsmessage.Resource{
					Header: dnsmessage.ResourceHeader{Name: q.Name, Type: q.Type, Class: dnsmessage.ClassINET, TTL: 60},
					Body:   b,
				})
			}
			out, err := resp.Pack()
			if err != nil {
				t.Error(err)
				continue
			}
			conn.WriteTo(out, addr)
		}
	}()
	return conn.LocalAddr().String()
}

func hasName(recs records, name string) bool {
	for _, byName := range recs {
		if _, ok := byName[name]; ok {
			return true
		}
	}
	return false
}
