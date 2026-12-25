package docker

import (
	"encoding/json"
	"testing"

	"github.com/moby/moby/api/types/container"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBlkioDevices(t *testing.T) {
	var c ContainerConfig
	require.NoError(t, json.Unmarshal([]byte(`{"blkioWeightDevice":{"/dev/vda":200},"blkioDeviceReadBps":{"/dev/vdb":2048,"/dev/vda":1048576},"blkioDeviceWriteIops":{"/dev/vda":100}}`), &c))
	var r container.Resources
	c.blkioDevices.apply(&r)
	require.Len(t, r.BlkioDeviceReadBps, 2)
	assert.Equal(t, "/dev/vda", r.BlkioDeviceReadBps[0].Path, "sorted by path")
	assert.Equal(t, uint64(1048576), r.BlkioDeviceReadBps[0].Rate)
	assert.Equal(t, uint16(200), r.BlkioWeightDevice[0].Weight)
	assert.Nil(t, r.BlkioDeviceWriteBps)

	live := map[string]any{}
	liveBlkioDevices(live, r)
	assert.Equal(t, map[string]uint64{"/dev/vda": 1048576, "/dev/vdb": 2048}, live["blkioDeviceReadBps"])
	assert.Equal(t, map[string]uint64{"/dev/vda": 200}, live["blkioWeightDevice"])
	assert.Equal(t, map[string]uint64{"/dev/vda": 100}, live["blkioDeviceWriteIops"])
	assert.Equal(t, map[string]uint64{}, live["blkioDeviceWriteBps"])
}
