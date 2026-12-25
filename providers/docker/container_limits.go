package docker

import (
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
