package docker

import (
	"testing"

	"github.com/moby/moby/api/types/container"
	"github.com/stretchr/testify/assert"
)

func TestDeviceRequests(t *testing.T) {
	gpus := []GpuRequest{
		{Count: -1, Capabilities: []string{"gpu"}},
		{DeviceIDs: []string{"0", "1"}, Driver: "nvidia", Capabilities: []string{"gpu", "compute"}, Options: map[string]string{"a": "b"}},
	}
	reqs := deviceRequests(gpus)
	assert.Equal(t, []container.DeviceRequest{
		{Count: -1, Capabilities: [][]string{{"gpu"}}},
		{Driver: "nvidia", DeviceIDs: []string{"0", "1"}, Capabilities: [][]string{{"gpu", "compute"}}, Options: map[string]string{"a": "b"}},
	}, reqs)
	assert.Equal(t, gpus, liveGpus(reqs))
	assert.Nil(t, deviceRequests(nil))
	assert.Equal(t, []GpuRequest{}, liveGpus(nil))
}
