package docker

import (
	"encoding/json"
	"testing"

	"github.com/moby/moby/api/types/container"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLiveContainer_Namespaces(t *testing.T) {
	live := liveContainer(container.InspectResponse{
		Config: &container.Config{},
		HostConfig: &container.HostConfig{
			PidMode: "host", IpcMode: "shareable", UsernsMode: "host",
			Runtime: "runc", Resources: container.Resources{CgroupParent: "picklr.slice"},
		},
	})
	assert.Equal(t, "host", live["pidMode"])
	assert.Equal(t, "shareable", live["ipcMode"])
	assert.Equal(t, "host", live["usernsMode"])
	assert.Equal(t, "picklr.slice", live["cgroupParent"])
	assert.Equal(t, "runc", live["runtime"])
}

func TestMergeLive_Namespaces(t *testing.T) {
	recorded := []byte(`{"pidMode":"host","ipcMode":"container:db","runtime":"runc"}`)
	out, err := mergeLive(recorded, map[string]any{"pidMode": "host", "ipcMode": "container:db", "runtime": "runc", "cgroupParent": ""})
	require.NoError(t, err)
	assert.JSONEq(t, string(recorded), string(out), "unset settings aren't compared")

	out, err = mergeLive(recorded, map[string]any{"pidMode": "", "ipcMode": "private", "runtime": "runc"})
	require.NoError(t, err)
	assert.JSONEq(t, `{"pidMode":"","ipcMode":"private","runtime":"runc"}`, string(out))
}

func TestMergeLive_VolumesFrom(t *testing.T) {
	recorded := []byte(`{"volumesFrom":["data:ro"]}`)
	live := liveContainer(container.InspectResponse{Config: &container.Config{}, HostConfig: &container.HostConfig{VolumesFrom: []string{"data:ro"}}})
	out, err := mergeLive(recorded, live)
	require.NoError(t, err)
	var got map[string]any
	require.NoError(t, json.Unmarshal(out, &got))
	assert.Equal(t, []any{"data:ro"}, got["volumesFrom"])

	out, err = mergeLive(recorded, map[string]any{"volumesFrom": []string{"data"}})
	require.NoError(t, err)
	assert.JSONEq(t, `{"volumesFrom":["data"]}`, string(out))
}
