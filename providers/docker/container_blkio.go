package docker

import (
	"sort"

	"github.com/moby/moby/api/types/blkiodev"
	"github.com/moby/moby/api/types/container"
)

// blkioDevices is a container's per-device block IO weights and throttles,
// device path to value. Docker doesn't change them on a running container,
// so a change replaces it.
type blkioDevices struct {
	WeightDevice map[string]uint16 `json:"blkioWeightDevice"`
	ReadBps      map[string]uint64 `json:"blkioDeviceReadBps"`
	WriteBps     map[string]uint64 `json:"blkioDeviceWriteBps"`
	ReadIops     map[string]uint64 `json:"blkioDeviceReadIops"`
	WriteIops    map[string]uint64 `json:"blkioDeviceWriteIops"`
}

// apply sets the devices on r, sorted by path.
func (b blkioDevices) apply(r *container.Resources) {
	for _, path := range sortedPaths(b.WeightDevice) {
		r.BlkioWeightDevice = append(r.BlkioWeightDevice, &blkiodev.WeightDevice{Path: path, Weight: b.WeightDevice[path]})
	}
	r.BlkioDeviceReadBps = throttles(b.ReadBps)
	r.BlkioDeviceWriteBps = throttles(b.WriteBps)
	r.BlkioDeviceReadIOps = throttles(b.ReadIops)
	r.BlkioDeviceWriteIOps = throttles(b.WriteIops)
}

func throttles(m map[string]uint64) []*blkiodev.ThrottleDevice {
	var out []*blkiodev.ThrottleDevice
	for _, path := range sortedPaths(m) {
		out = append(out, &blkiodev.ThrottleDevice{Path: path, Rate: m[path]})
	}
	return out
}

func sortedPaths[V any](m map[string]V) []string {
	paths := make([]string, 0, len(m))
	for p := range m {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	return paths
}

// liveBlkioDevices records a container's device weights and throttles as
// device path to value.
func liveBlkioDevices(live map[string]any, r container.Resources) {
	weights := map[string]uint64{}
	for _, w := range r.BlkioWeightDevice {
		weights[w.Path] = uint64(w.Weight)
	}
	live["blkioWeightDevice"] = weights
	for key, list := range map[string][]*blkiodev.ThrottleDevice{
		"blkioDeviceReadBps":   r.BlkioDeviceReadBps,
		"blkioDeviceWriteBps":  r.BlkioDeviceWriteBps,
		"blkioDeviceReadIops":  r.BlkioDeviceReadIOps,
		"blkioDeviceWriteIops": r.BlkioDeviceWriteIOps,
	} {
		m := map[string]uint64{}
		for _, t := range list {
			m[t.Path] = t.Rate
		}
		live[key] = m
	}
}
