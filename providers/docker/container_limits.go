package docker

import (
	"fmt"
	"sort"

	"github.com/moby/moby/api/types/container"
)

// UlimitConfig is one resource limit (Container.pkl Ulimit).
type UlimitConfig struct {
	Soft int64 `json:"soft"`
	Hard int64 `json:"hard"`
}

// containerUlimits converts the configured limits, sorted by name.
func containerUlimits(limits map[string]UlimitConfig) []*container.Ulimit {
	names := make([]string, 0, len(limits))
	for n := range limits {
		names = append(names, n)
	}
	sort.Strings(names)
	var out []*container.Ulimit
	for _, n := range names {
		out = append(out, &container.Ulimit{Name: n, Soft: limits[n].Soft, Hard: limits[n].Hard})
	}
	return out
}

// liveUlimits returns a container's limits in the shape ulimits records
// them.
func liveUlimits(limits []*container.Ulimit) map[string]any {
	out := map[string]any{}
	for _, u := range limits {
		if u != nil {
			out[u.Name] = map[string]any{"soft": float64(u.Soft), "hard": float64(u.Hard)}
		}
	}
	return out
}

// DeviceConfig is one host device (Container.pkl Device).
type DeviceConfig struct {
	HostPath      string `json:"hostPath"`
	ContainerPath string `json:"containerPath"`
	Permissions   string `json:"permissions"`
}

// containerDevices converts the configured devices.
func containerDevices(devices []DeviceConfig) []container.DeviceMapping {
	var out []container.DeviceMapping
	for _, d := range devices {
		out = append(out, container.DeviceMapping{
			PathOnHost:        d.HostPath,
			PathInContainer:   d.ContainerPath,
			CgroupPermissions: d.Permissions,
		})
	}
	return out
}

// liveDevices returns a container's devices in the shape devices records
// them.
func liveDevices(devices []container.DeviceMapping) []any {
	out := []any{}
	for _, d := range devices {
		out = append(out, map[string]any{
			"hostPath":      d.PathOnHost,
			"containerPath": d.PathInContainer,
			"permissions":   d.CgroupPermissions,
		})
	}
	return out
}

// matchDevices returns the recorded devices when each is live with the same
// paths and permissions, otherwise the live ones, which show as drift.
func matchDevices(recorded, live any) any {
	rec, _ := recorded.([]any)
	liveList, _ := live.([]any)
	for _, r := range rec {
		found := false
		for _, l := range liveList {
			if fmt.Sprint(r) == fmt.Sprint(l) {
				found = true
				break
			}
		}
		if !found {
			return liveList
		}
	}
	return recorded
}
