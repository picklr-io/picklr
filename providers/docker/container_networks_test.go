package docker

import (
	"net"
	"net/netip"
	"testing"

	"github.com/moby/moby/api/types/network"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLiveNetworks(t *testing.T) {
	names, aliases := liveNetworks(map[string]*network.EndpointSettings{
		"front": {Aliases: []string{"api", "abc123"}},
		"back":  {Aliases: []string{"api"}},
	})
	assert.Equal(t, []string{"back", "front"}, names)
	assert.Equal(t, []string{"api"}, aliases, "only aliases on every network")
}

func TestMergeLive_Networks(t *testing.T) {
	live := map[string]any{"networks": []string{"back", "extra", "front"}, "networkAliases": []string{"api"}}

	out, err := mergeLive([]byte(`{"networks":["front","back"],"networkAliases":["api"]}`), live)
	require.NoError(t, err)
	assert.JSONEq(t, `{"networks":["front","back"],"networkAliases":["api"]}`, string(out))

	out, err = mergeLive([]byte(`{"networks":["front","gone"],"networkAliases":["api","db"]}`), live)
	require.NoError(t, err)
	assert.JSONEq(t, `{"networks":["back","extra","front"],"networkAliases":["api"]}`, string(out))

	// References can't be compared, so they're left alone.
	out, err = mergeLive([]byte(`{"networks":["ptr://docker_network/n/name"]}`), live)
	require.NoError(t, err)
	assert.JSONEq(t, `{"networks":["ptr://docker_network/n/name"]}`, string(out))
}

func TestFirstNetwork(t *testing.T) {
	first := func(c ContainerConfig) *network.NetworkingConfig {
		cfg, err := firstNetwork(c)
		require.NoError(t, err)
		return cfg
	}
	assert.Nil(t, first(ContainerConfig{Aliases: []string{"api"}}))
	assert.Nil(t, first(ContainerConfig{Networks: []string{"n"}}))
	cfg := first(ContainerConfig{Networks: []string{"n", "m"}, Aliases: []string{"api"}})
	require.NotNil(t, cfg)
	assert.Equal(t, []string{"api"}, cfg.EndpointsConfig["n"].Aliases)
	assert.Len(t, cfg.EndpointsConfig, 1)

	cfg = first(ContainerConfig{Networks: []string{"n"}, IPv4Address: "10.5.0.10", MacAddress: "02:42:AC:11:00:02"})
	require.NotNil(t, cfg)
	assert.Equal(t, "10.5.0.10", cfg.EndpointsConfig["n"].IPAMConfig.IPv4Address.String())
	assert.Equal(t, "02:42:ac:11:00:02", net.HardwareAddr(cfg.EndpointsConfig["n"].MacAddress).String())

	_, err := firstNetwork(ContainerConfig{Networks: []string{"n"}, IPv4Address: "fd00::1"})
	assert.ErrorContains(t, err, "invalid ipv4Address")
	_, err = firstNetwork(ContainerConfig{Networks: []string{"n"}, MacAddress: "nope"})
	assert.ErrorContains(t, err, "invalid macAddress")
}

func TestMergeLive_Addresses(t *testing.T) {
	eps := map[string]*network.EndpointSettings{
		"a": {IPAddress: netip.MustParseAddr("10.5.0.10"), MacAddress: network.HardwareAddr{2, 0x42, 0xac, 0x11, 0, 2}},
		"b": {IPAddress: netip.MustParseAddr("172.18.0.3")},
	}
	ipv4, macs := liveAddresses(eps)
	assert.Equal(t, []string{"10.5.0.10", "172.18.0.3"}, ipv4)
	assert.Equal(t, []string{"02:42:ac:11:00:02"}, macs)
	live := map[string]any{"ipv4Address": ipv4, "macAddress": macs, "networkMode": "host"}

	out, err := mergeLive([]byte(`{"ipv4Address":"10.5.0.10","macAddress":"02:42:ac:11:00:02","networkMode":"host"}`), live)
	require.NoError(t, err)
	assert.JSONEq(t, `{"ipv4Address":"10.5.0.10","macAddress":"02:42:ac:11:00:02","networkMode":"host"}`, string(out))

	out, err = mergeLive([]byte(`{"ipv4Address":"10.5.0.99","networkMode":"none"}`), live)
	require.NoError(t, err)
	assert.JSONEq(t, `{"ipv4Address":"10.5.0.10","networkMode":"host"}`, string(out))
}
