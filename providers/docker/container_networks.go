package docker

import (
	"context"
	"fmt"
	"sort"

	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"
)

// firstNetwork returns the endpoint settings for the container's first
// network (its network mode), with the aliases.
func firstNetwork(networks, aliases []string) *network.NetworkingConfig {
	if len(networks) == 0 || len(aliases) == 0 {
		return nil
	}
	return &network.NetworkingConfig{EndpointsConfig: map[string]*network.EndpointSettings{
		networks[0]: {Aliases: aliases},
	}}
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
