package dns

import (
	"context"
	"testing"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/net/dns/dnsmessage"
)

func TestConfigureServer(t *testing.T) {
	addr := serve(t, records{dnsmessage.TypeA: {"db.internal.": {&dnsmessage.AResource{A: [4]byte{192, 168, 1, 9}}}}})
	p := New()
	resp, err := p.Configure(context.Background(), &pb.ConfigureRequest{ConfigJson: []byte(`{"server":"` + addr + `"}`)})
	require.NoError(t, err)
	assert.Empty(t, resp.Diagnostics)
	assert.Equal(t, []any{"192.168.1.9"}, read(t, p, "dns_a_record_data", map[string]string{"host": "db.internal"})["addrs"])

	// No settings go back to the system resolver.
	resp, err = p.Configure(context.Background(), &pb.ConfigureRequest{})
	require.NoError(t, err)
	assert.Empty(t, resp.Diagnostics)
	_, err = p.ReadData(context.Background(), readReq("dns_a_record_data", `{"host":"db.internal"}`))
	assert.Error(t, err)

	resp, err = p.Configure(context.Background(), &pb.ConfigureRequest{ConfigJson: []byte(`{"server":"10.0.0.2"}`)})
	require.NoError(t, err)
	require.Len(t, resp.Diagnostics, 1)
	assert.Contains(t, resp.Diagnostics[0].Detail, "want host:port")
}
