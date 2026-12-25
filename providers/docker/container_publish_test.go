package docker

import (
	"testing"

	"github.com/moby/moby/api/types/network"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPublishPorts(t *testing.T) {
	bindings, exposed := network.PortMap{}, network.PortSet{}
	require.NoError(t, publishPorts([]PublishConfig{
		{ContainerPort: 80, HostPort: 8080, HostIP: "127.0.0.1"},
		{ContainerPort: 53, Protocol: "udp"},
	}, bindings, exposed))
	assert.Len(t, exposed, 2)

	live := livePublish(bindings)
	assert.ElementsMatch(t, []any{
		map[string]any{"containerPort": float64(80), "protocol": "tcp", "hostPort": float64(8080), "hostIp": "127.0.0.1"},
		map[string]any{"containerPort": float64(53), "protocol": "udp"},
	}, live)

	err := publishPorts([]PublishConfig{{ContainerPort: 80, HostIP: "localhost"}}, network.PortMap{}, network.PortSet{})
	assert.ErrorContains(t, err, "invalid hostIp")
}

func TestMatchPublish(t *testing.T) {
	live := []any{
		map[string]any{"containerPort": float64(80), "protocol": "tcp", "hostPort": float64(8080), "hostIp": "127.0.0.1"},
		map[string]any{"containerPort": float64(53), "protocol": "udp"},
	}
	rec := []any{
		map[string]any{"containerPort": float64(80), "protocol": "tcp", "hostPort": float64(8080), "hostIp": "127.0.0.1"},
		map[string]any{"containerPort": float64(53), "protocol": "udp"},
	}
	assert.Equal(t, rec, matchPublish(rec, live))

	moved := []any{map[string]any{"containerPort": float64(80), "protocol": "tcp", "hostIp": "0.0.0.0"}}
	assert.Equal(t, live, matchPublish(moved, live), "a different host address is drift")
}

func TestMergeLive_PortsAlongsidePublish(t *testing.T) {
	live := map[string]any{
		"ports":   map[string]int{"8081": 81, "8080": 80},
		"publish": []any{},
	}
	out, err := mergeLive([]byte(`{"ports":{"8081":81}}`), live)
	require.NoError(t, err)
	assert.JSONEq(t, `{"ports":{"8081":81}}`, string(out))

	out, err = mergeLive([]byte(`{"ports":{"8081":82}}`), live)
	require.NoError(t, err)
	assert.JSONEq(t, `{"ports":{"8081":81}}`, string(out))
}
