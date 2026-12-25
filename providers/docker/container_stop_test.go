package docker

import (
	"testing"

	"github.com/moby/moby/api/types/container"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLiveContainer_StopAndInit(t *testing.T) {
	init := true
	timeout := 3
	live := liveContainer(container.InspectResponse{
		Config:     &container.Config{StopSignal: "SIGQUIT", StopTimeout: &timeout},
		HostConfig: &container.HostConfig{Init: &init},
	})
	assert.Equal(t, "SIGQUIT", live["stopSignal"])
	assert.Equal(t, 3, live["stopTimeout"])
	assert.Equal(t, true, live["init"])

	live = liveContainer(container.InspectResponse{Config: &container.Config{}, HostConfig: &container.HostConfig{}})
	assert.Equal(t, 10, live["stopTimeout"], "an unset timeout is Docker's default")
	assert.Equal(t, false, live["init"])
}

func TestMergeLive_StopSignal(t *testing.T) {
	out, err := mergeLive([]byte(`{"stopSignal":"quit","stopTimeout":3,"init":true}`),
		map[string]any{"stopSignal": "SIGQUIT", "stopTimeout": 3, "init": true})
	require.NoError(t, err)
	assert.JSONEq(t, `{"stopSignal":"quit","stopTimeout":3,"init":true}`, string(out), "the same signal spelled differently is no drift")

	out, err = mergeLive([]byte(`{"stopSignal":"SIGQUIT","stopTimeout":3,"init":true}`),
		map[string]any{"stopSignal": "SIGTERM", "stopTimeout": 10, "init": false})
	require.NoError(t, err)
	assert.JSONEq(t, `{"stopSignal":"SIGTERM","stopTimeout":10,"init":false}`, string(out))
}
