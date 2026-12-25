package dns

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"golang.org/x/net/dns/dnsmessage"
)

func n(s string) dnsmessage.Name { return dnsmessage.MustNewName(s) }

func TestRecordLookups(t *testing.T) {
	p := testProvider(t, records{
		dnsmessage.TypeTXT: {"example.test.": {
			&dnsmessage.TXTResource{TXT: []string{"v=spf1 -all"}},
			&dnsmessage.TXTResource{TXT: []string{"google-site-verification=abc"}},
		}},
		dnsmessage.TypeCNAME: {"www.example.test.": {&dnsmessage.CNAMEResource{CNAME: n("web.example.test.")}}},
		dnsmessage.TypeMX: {"example.test.": {
			&dnsmessage.MXResource{Pref: 20, MX: n("mx2.example.test.")},
			&dnsmessage.MXResource{Pref: 10, MX: n("mx1.example.test.")},
		}},
		dnsmessage.TypeNS: {"example.test.": {
			&dnsmessage.NSResource{NS: n("ns2.example.test.")},
			&dnsmessage.NSResource{NS: n("ns1.example.test.")},
		}},
		dnsmessage.TypeSRV: {"_sip._tcp.example.test.": {
			&dnsmessage.SRVResource{Priority: 10, Weight: 5, Port: 5060, Target: n("b.example.test.")},
			&dnsmessage.SRVResource{Priority: 10, Weight: 50, Port: 5060, Target: n("a.example.test.")},
			&dnsmessage.SRVResource{Priority: 0, Weight: 0, Port: 5061, Target: n("c.example.test.")},
		}},
	})
	host := map[string]string{"host": "example.test"}

	assert.Equal(t, []any{"google-site-verification=abc", "v=spf1 -all"}, read(t, p, "dns_txt_record_set_data", host)["records"])
	assert.Equal(t, "web.example.test.", read(t, p, "dns_cname_record_data", map[string]string{"host": "www.example.test"})["cname"])
	assert.Equal(t, []any{
		map[string]any{"preference": 10.0, "exchange": "mx1.example.test."},
		map[string]any{"preference": 20.0, "exchange": "mx2.example.test."},
	}, read(t, p, "dns_mx_record_set_data", host)["mx"])
	assert.Equal(t, []any{"ns1.example.test.", "ns2.example.test."}, read(t, p, "dns_ns_record_set_data", host)["nameservers"])

	srv := read(t, p, "dns_srv_record_set_data", map[string]string{"service": "sip", "proto": "tcp", "domain": "example.test"})
	assert.Equal(t, "_sip._tcp.example.test.", srv["name"])
	var targets []any
	for _, s := range srv["srv"].([]any) {
		targets = append(targets, s.(map[string]any)["target"])
	}
	assert.Equal(t, []any{"c.example.test.", "a.example.test.", "b.example.test."}, targets, "priority, then weight highest first")
}

func TestSRVNeedsAllParts(t *testing.T) {
	p := testProvider(t, records{})
	_, err := p.ReadData(t.Context(), readReq("dns_srv_record_set_data", `{"service":"sip","domain":"example.test"}`))
	assert.ErrorContains(t, err, "service, proto and domain are required")
}
