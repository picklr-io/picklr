package docker

import "github.com/moby/moby/api/types/container"

// GpuRequest is a request for devices, usually GPUs, from a device driver.
// Count -1 means all of them.
type GpuRequest struct {
	Count        int               `json:"count,omitempty"`
	DeviceIDs    []string          `json:"deviceIds,omitempty"`
	Driver       string            `json:"driver,omitempty"`
	Capabilities []string          `json:"capabilities"`
	Options      map[string]string `json:"options,omitempty"`
}

// deviceRequests turns the requests into Docker's, each needing all of its
// capabilities.
func deviceRequests(gpus []GpuRequest) []container.DeviceRequest {
	var out []container.DeviceRequest
	for _, g := range gpus {
		out = append(out, container.DeviceRequest{
			Driver:       g.Driver,
			Count:        g.Count,
			DeviceIDs:    g.DeviceIDs,
			Capabilities: [][]string{g.Capabilities},
			Options:      g.Options,
		})
	}
	return out
}

// liveGpus reads a container's device requests back in the configured form
// (one capability set per request, as Picklr creates them).
func liveGpus(reqs []container.DeviceRequest) []GpuRequest {
	out := []GpuRequest{}
	for _, r := range reqs {
		g := GpuRequest{Count: r.Count, DeviceIDs: r.DeviceIDs, Driver: r.Driver, Options: r.Options}
		if len(r.Capabilities) > 0 {
			g.Capabilities = r.Capabilities[0]
		}
		if len(g.Options) == 0 {
			g.Options = nil
		}
		out = append(out, g)
	}
	return out
}
