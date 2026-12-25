package docker

import (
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
	assert.Nil(t, firstNetwork(nil, []string{"api"}))
	assert.Nil(t, firstNetwork([]string{"n"}, nil))
	cfg := firstNetwork([]string{"n", "m"}, []string{"api"})
	require.NotNil(t, cfg)
	assert.Equal(t, []string{"api"}, cfg.EndpointsConfig["n"].Aliases)
	assert.Len(t, cfg.EndpointsConfig, 1)
}
