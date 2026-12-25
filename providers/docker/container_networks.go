package docker

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"sort"
	"strings"

	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"
)

// firstNetwork returns the endpoint settings for the container's first
// network (its network mode): the aliases and any fixed IPv4 or MAC address.
func firstNetwork(c ContainerConfig) (*network.NetworkingConfig, error) {
	if len(c.Networks) == 0 || (len(c.Aliases) == 0 && c.IPv4Address == "" && c.MacAddress == "") {
		return nil, nil
	}
	ep := &network.EndpointSettings{Aliases: c.Aliases}
	if c.IPv4Address != "" {
		addr, err := netip.ParseAddr(c.IPv4Address)
		if err != nil || !addr.Is4() {
			return nil, fmt.Errorf("invalid ipv4Address %q", c.IPv4Address)
		}
		ep.IPAMConfig = &network.EndpointIPAMConfig{IPv4Address: addr}
	}
	if c.MacAddress != "" {
		mac, err := net.ParseMAC(c.MacAddress)
		if err != nil {
			return nil, fmt.Errorf("invalid macAddress %q: %w", c.MacAddress, err)
		}
		ep.MacAddress = network.HardwareAddr(mac)
	}
	return &network.NetworkingConfig{EndpointsConfig: map[string]*network.EndpointSettings{
		c.Networks[0]: ep,
	}}, nil
}

// liveAddresses returns a container's IPv4 and MAC addresses on all its
// networks, sorted.
func liveAddresses(eps map[string]*network.EndpointSettings) (ipv4, macs []string) {
	ipv4, macs = []string{}, []string{}
	for _, ep := range eps {
		if ep == nil {
			continue
		}
		if ep.IPAddress.IsValid() {
			ipv4 = append(ipv4, ep.IPAddress.String())
		}
		if len(ep.MacAddress) > 0 {
			macs = append(macs, strings.ToLower(net.HardwareAddr(ep.MacAddress).String()))
		}
	}
	sort.Strings(ipv4)
	sort.Strings(macs)
	return ipv4, macs
}

// matchOne returns recorded when it is one of the live values (an address
// on any network), otherwise the first live value, or "" when there is none.
func matchOne(recorded, live any) any {
	rec, _ := recorded.(string)
	var vals []string
	switch l := live.(type) {
	case []string:
		vals = l
	case []any:
		for _, v := range l {
			if s, ok := v.(string); ok {
				vals = append(vals, s)
			}
		}
	}
	for _, v := range vals {
		if strings.EqualFold(v, rec) {
			return recorded
		}
	}
	if len(vals) > 0 {
		return vals[0]
	}
	return ""
}

// connectNetworks attaches a created container to its other networks before
// it starts. (Only the first network used to be joined; the rest of the
// listing was ignored.)
func (p *Provider) connectNetworks(ctx context.Context, id string, networks, aliases []string) error {
	for i := 1; i < len(networks); i++ {
		var ep *network.EndpointSettings
		if len(aliases) > 0 {
			ep = &network.EndpointSettings{Aliases: aliases}
		}
		if _, err := p.client.NetworkConnect(ctx, networks[i], client.NetworkConnectOptions{
			Container:      id,
			EndpointConfig: ep,
		}); err != nil {
			return fmt.Errorf("failed to connect to network %s: %w", networks[i], err)
		}
	}
	return nil
}

// liveNetworks returns the names of a container's networks, sorted, and the
// aliases it has on every one of them.
func liveNetworks(eps map[string]*network.EndpointSettings) (names, aliases []string) {
	counts := map[string]int{}
	for name, ep := range eps {
		names = append(names, name)
		if ep == nil {
			continue
		}
		seen := map[string]bool{}
		for _, a := range ep.Aliases {
			if !seen[a] {
				seen[a] = true
				counts[a]++
			}
		}
	}
	for a, n := range counts {
		if n == len(eps) {
			aliases = append(aliases, a)
		}
	}
	sort.Strings(names)
	sort.Strings(aliases)
	if names == nil {
		names = []string{}
	}
	if aliases == nil {
		aliases = []string{}
	}
	return names, aliases
}

// containsAll returns recorded when every recorded name is live, otherwise
// the live names, which differ from the recorded ones and show as drift.
// Names the daemon adds (a network joined by hand, the container's own
// alias) aren't drift.
func containsAll(recorded, live any) any {
	rec, _ := recorded.([]any)
	var names []string
	switch l := live.(type) {
	case []string:
		names = l
	case []any:
		for _, v := range l {
			if s, ok := v.(string); ok {
				names = append(names, s)
			}
		}
	}
	have := map[string]bool{}
	for _, n := range names {
		have[n] = true
	}
	for _, r := range rec {
		if s, _ := r.(string); !have[s] {
			out := make([]any, len(names))
			for i, n := range names {
				out[i] = n
			}
			return out
		}
	}
	return recorded
}

// resolveContainerModes replaces a container ID that Docker records for a
// "container:<name>" network, PID or IPC mode with that container's name. A
// container that no longer exists keeps its ID, which differs from the
// configured name and shows as drift: the namespace it shared is gone.
func (p *Provider) resolveContainerModes(ctx context.Context, live map[string]any) {
	for _, key := range []string{"networkMode", "pidMode", "ipcMode"} {
		mode, _ := live[key].(string)
		id, ok := strings.CutPrefix(mode, "container:")
		if !ok || id == "" {
			continue
		}
		res, err := p.client.ContainerInspect(ctx, id, client.ContainerInspectOptions{})
		if err != nil || res.Container.Name == "" {
			continue
		}
		live[key] = "container:" + strings.TrimPrefix(res.Container.Name, "/")
	}
}
