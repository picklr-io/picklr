package dns

import (
	"context"
	"encoding/json"
	"testing"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/net/dns/dnsmessage"
)

func read(t *testing.T, p *Provider, typ string, cfg any) map[string]any {
	t.Helper()
	in, err := json.Marshal(cfg)
	require.NoError(t, err)
	resp, err := p.ReadData(context.Background(), &pb.ReadDataRequest{Type: typ, ConfigJson: in})
	require.NoError(t, err)
	var out map[string]any
	require.NoError(t, json.Unmarshal(resp.StateJson, &out))
	return out
}

func testProvider(t *testing.T, recs records) *Provider {
	return &Provider{resolver: newResolver(serve(t, recs))}
}

func TestAddressLookups(t *testing.T) {
	p := testProvider(t, records{
		dnsmessage.TypeA: {"web.test.": {
			&dnsmessage.AResource{A: [4]byte{10, 0, 0, 2}},
			&dnsmessage.AResource{A: [4]byte{10, 0, 0, 1}},
		}},
		dnsmessage.TypeAAAA: {"web.test.": {
			&dnsmessage.AAAAResource{AAAA: [16]byte{0x20, 0x01, 0x0d, 0xb8, 15: 1}},
		}},
	})
	out := read(t, p, "dns_a_record_data", map[string]string{"host": "web.test"})
	assert.Equal(t, []any{"10.0.0.1", "10.0.0.2"}, out["addrs"], "sorted")
	assert.Equal(t, "web.test", out["host"])
	assert.Equal(t, []any{"2001:db8::1"}, read(t, p, "dns_aaaa_record_data", map[string]string{"host": "web.test"})["addrs"])
}

func TestLookupErrors(t *testing.T) {
	p := testProvider(t, records{})
	_, err := p.ReadData(context.Background(), &pb.ReadDataRequest{Type: "dns_a_record_data", ConfigJson: []byte(`{"host":""}`)})
	assert.ErrorContains(t, err, "host is empty")
	_, err = p.ReadData(context.Background(), &pb.ReadDataRequest{Type: "dns_a_record_data", ConfigJson: []byte(`{"host":"nothing.test"}`)})
	assert.ErrorContains(t, err, "dns_a_record_data")
	assert.ErrorContains(t, err, "no such host")
	_, err = p.ReadData(context.Background(), &pb.ReadDataRequest{Type: "dns_x_data", ConfigJson: []byte(`{}`)})
	assert.ErrorContains(t, err, "unknown data source type")
}

// localhost needs no server: Go's resolver answers it from the hosts file
// or itself.
func TestSystemResolverLocalhost(t *testing.T) {
	assert.Contains(t, read(t, New(), "dns_a_record_data", map[string]string{"host": "localhost"})["addrs"], "127.0.0.1")
}

func readReq(typ, cfg string) *pb.ReadDataRequest {
	return &pb.ReadDataRequest{Type: typ, ConfigJson: []byte(cfg)}
}
