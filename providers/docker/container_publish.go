package docker

import (
	"fmt"
	"net/netip"
	"sort"
	"strconv"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
)

// PublishConfig is one published port (Container.pkl Publish).
type PublishConfig struct {
	ContainerPort int    `json:"containerPort"`
	HostPort      int    `json:"hostPort,omitempty"`
	Protocol      string `json:"protocol"`
	HostIP        string `json:"hostIp,omitempty"`
}

// publishPorts adds the publish entries to the container's port bindings. A
// missing host port lets the daemon pick one; a missing host IP binds every
// interface.
func publishPorts(publish []PublishConfig, bindings network.PortMap, exposed network.PortSet) error {
	for _, pc := range publish {
		proto := pc.Protocol
		if proto == "" {
			proto = "tcp"
		}
		port, err := network.ParsePort(fmt.Sprintf("%d/%s", pc.ContainerPort, proto))
		if err != nil {
			return fmt.Errorf("invalid published port %d/%s: %w", pc.ContainerPort, proto, err)
		}
		b := network.PortBinding{}
		if pc.HostPort != 0 {
			b.HostPort = strconv.Itoa(pc.HostPort)
		}
		if pc.HostIP != "" {
			if b.HostIP, err = netip.ParseAddr(pc.HostIP); err != nil {
				return fmt.Errorf("invalid hostIp %q for port %d/%s: %w", pc.HostIP, pc.ContainerPort, proto, err)
			}
		}
		exposed[port] = struct{}{}
		bindings[port] = append(bindings[port], b)
	}
	return nil
}

// publishedPorts returns the host ports the daemon bound for a running
// container, keyed "<containerPort>/<protocol>" (the first binding wins when
// a port is bound on several addresses).
func publishedPorts(c container.InspectResponse) map[string]int {
	if c.NetworkSettings == nil {
		return nil
	}
	out := map[string]int{}
	for port, bindings := range c.NetworkSettings.Ports {
		for _, b := range bindings {
			if n, err := strconv.Atoi(b.HostPort); err == nil {
				key := port.String()
				if _, seen := out[key]; !seen {
					out[key] = n
				}
			}
		}
	}
	return out
}

// livePublish returns a container's configured port bindings in the shape
// publish records them.
func livePublish(bindings network.PortMap) []any {
	out := []any{}
	for port, bs := range bindings {
		for _, b := range bs {
			m := map[string]any{
				"containerPort": float64(port.Num()),
				"protocol":      string(port.Proto()),
			}
			if n, err := strconv.Atoi(b.HostPort); err == nil {
				m["hostPort"] = float64(n)
			}
			if b.HostIP.IsValid() && !b.HostIP.IsUnspecified() {
				m["hostIp"] = b.HostIP.String()
			}
			out = append(out, m)
		}
	}
	sort.Slice(out, func(i, j int) bool { return fmt.Sprint(out[i]) < fmt.Sprint(out[j]) })
	return out
}

// matchPublish returns the recorded publish entries when each still has a
// live binding with the same container port, protocol and (where recorded)
// host port and host IP; otherwise the live bindings, which differ from the
// recorded ones and show as drift. Bindings from ports aren't compared here.
func matchPublish(recorded, live any) any {
	rec, _ := recorded.([]any)
	liveBindings, _ := live.([]any)
	for _, r := range rec {
		rm, _ := r.(map[string]any)
		found := false
		for _, l := range liveBindings {
			lm, _ := l.(map[string]any)
			if publishMatches(rm, lm) {
				found = true
				break
			}
		}
		if !found {
			return liveBindings
		}
	}
	return recorded
}

func publishMatches(rec, live map[string]any) bool {
	proto, _ := rec["protocol"].(string)
	if proto == "" {
		proto = "tcp"
	}
	if toFloat(rec["containerPort"]) != toFloat(live["containerPort"]) || proto != live["protocol"] {
		return false
	}
	if hp, ok := rec["hostPort"]; ok && hp != nil && toFloat(hp) != toFloat(live["hostPort"]) {
		return false
	}
	if ip, ok := rec["hostIp"].(string); ok && ip != "" {
		addr, err := netip.ParseAddr(ip)
		liveIP, _ := live["hostIp"].(string)
		if err != nil || addr.String() != liveIP {
			return false
		}
	}
	return true
}

func toFloat(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case int:
		return float64(n)
	}
	return -1
}
