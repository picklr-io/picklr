package docker

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNetworkIPAM(t *testing.T) {
	ipam, err := networkIPAM([]IPAMRange{
		{Subnet: "172.28.0.0/16", Gateway: "172.28.0.1", IPRange: "172.28.5.0/24"},
		{Subnet: "fd00:dead::/64"},
	})
	require.NoError(t, err)
	require.Len(t, ipam.Config, 2)
	assert.Equal(t, "172.28.0.1", ipam.Config[0].Gateway.String())
	assert.False(t, ipam.Config[1].Gateway.IsValid())

	for _, bad := range []IPAMRange{
		{Subnet: "nope"},
		{Subnet: "172.28.0.0/16", Gateway: "10.0.0.1"},
		{Subnet: "172.28.0.0/16", IPRange: "172.0.0.0/8"},
	} {
		_, err := networkIPAM([]IPAMRange{bad})
		assert.Error(t, err, bad)
	}
}

func TestMergeLive_IPAM(t *testing.T) {
	ipam, err := networkIPAM([]IPAMRange{{Subnet: "172.28.0.0/16", Gateway: "172.28.0.1"}})
	require.NoError(t, err)
	live := map[string]any{"ipam": liveIPAM(ipam.Config), "enableIpv6": false}

	// Only the subnet was configured: the daemon's gateway isn't drift.
	inputs := []byte(`{"name":"n","ipam":[{"subnet":"172.28.0.0/16"}]}`)
	out, err := mergeLive(inputs, live)
	require.NoError(t, err)
	assert.JSONEq(t, string(inputs), string(out))

	// A different gateway is.
	out, err = mergeLive([]byte(`{"ipam":[{"subnet":"172.28.0.0/16","gateway":"172.28.0.9"}]}`), live)
	require.NoError(t, err)
	assert.JSONEq(t, `{"ipam":[{"subnet":"172.28.0.0/16","gateway":"172.28.0.1"}]}`, string(out))

	// So is a missing subnet.
	out, err = mergeLive([]byte(`{"ipam":[{"subnet":"10.0.0.0/8"}]}`), live)
	require.NoError(t, err)
	var got map[string]any
	require.NoError(t, json.Unmarshal(out, &got))
	assert.Equal(t, []any{map[string]any{"subnet": "172.28.0.0/16", "gateway": "172.28.0.1"}}, got["ipam"])

	// Networks without ipam or IPv6 in their inputs never compare them.
	out, err = mergeLive([]byte(`{"name":"n"}`), live)
	require.NoError(t, err)
	assert.JSONEq(t, `{"name":"n"}`, string(out))
}
