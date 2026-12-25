package docker

import (
	"testing"

	"github.com/moby/moby/api/types/container"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestApplyDNS(t *testing.T) {
	hc := &container.HostConfig{}
	require.NoError(t, applyDNS(hc, ContainerConfig{
		DNS:        []string{"1.1.1.1", "2606:4700:4700::1111"},
		DNSSearch:  []string{"example.test"},
		ExtraHosts: map[string]string{"db": "10.0.0.5", "host": "host-gateway", "v6": "fd00::1"},
	}))
	assert.Len(t, hc.DNS, 2)
	assert.Equal(t, []string{"db:10.0.0.5", "host:host-gateway", "v6:fd00::1"}, hc.ExtraHosts)
	assert.Equal(t, map[string]string{"db": "10.0.0.5", "host": "host-gateway", "v6": "fd00::1"}, liveExtraHosts(hc.ExtraHosts))

	assert.ErrorContains(t, applyDNS(&container.HostConfig{}, ContainerConfig{DNS: []string{"dns.google"}}), "invalid dns server")
	assert.ErrorContains(t, applyDNS(&container.HostConfig{}, ContainerConfig{ExtraHosts: map[string]string{"x": "nope"}}), "invalid address")
}

func TestMergeLive_DNS(t *testing.T) {
	live := map[string]any{
		"dns":        []string{"2606:4700:4700::1111"},
		"extraHosts": map[string]string{"db": "10.0.0.5", "added": "10.0.0.9"},
		"hostname":   "web",
	}
	in := `{"dns":["2606:4700:4700:0::1111"],"extraHosts":{"db":"10.0.0.5"},"hostname":"web"}`
	out, err := mergeLive([]byte(in), live)
	require.NoError(t, err)
	assert.JSONEq(t, in, string(out))

	out, err = mergeLive([]byte(`{"dns":["1.1.1.1"],"hostname":"api"}`), live)
	require.NoError(t, err)
	assert.JSONEq(t, `{"dns":["2606:4700:4700::1111"],"hostname":"web"}`, string(out))
}
