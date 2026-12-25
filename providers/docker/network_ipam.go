package docker

import (
	"fmt"
	"net/netip"

	"github.com/moby/moby/api/types/network"
)

// networkIPAM converts the configured address ranges for NetworkCreate.
func networkIPAM(ranges []IPAMRange) (*network.IPAM, error) {
	ipam := &network.IPAM{}
	for _, r := range ranges {
		var cfg network.IPAMConfig
		var err error
		if cfg.Subnet, err = netip.ParsePrefix(r.Subnet); err != nil {
			return nil, fmt.Errorf("invalid ipam subnet %q: %w", r.Subnet, err)
		}
		if r.Gateway != "" {
			if cfg.Gateway, err = netip.ParseAddr(r.Gateway); err != nil {
				return nil, fmt.Errorf("invalid ipam gateway %q: %w", r.Gateway, err)
			}
			if !cfg.Subnet.Contains(cfg.Gateway) {
				return nil, fmt.Errorf("ipam gateway %s is outside subnet %s", r.Gateway, r.Subnet)
			}
		}
		if r.IPRange != "" {
			if cfg.IPRange, err = netip.ParsePrefix(r.IPRange); err != nil {
				return nil, fmt.Errorf("invalid ipam ipRange %q: %w", r.IPRange, err)
			}
			if !cfg.Subnet.Contains(cfg.IPRange.Addr()) || cfg.IPRange.Bits() < cfg.Subnet.Bits() {
				return nil, fmt.Errorf("ipam ipRange %s is outside subnet %s", r.IPRange, r.Subnet)
			}
		}
		ipam.Config = append(ipam.Config, cfg)
	}
	return ipam, nil
}

// liveIPAM returns a network's address ranges in the shape the configuration
// records them.
func liveIPAM(configs []network.IPAMConfig) []any {
	out := []any{}
	for _, c := range configs {
		m := map[string]any{"subnet": c.Subnet.String()}
		if c.Gateway.IsValid() {
			m["gateway"] = c.Gateway.String()
		}
		if c.IPRange.IsValid() {
			m["ipRange"] = c.IPRange.String()
		}
		out = append(out, m)
	}
	return out
}

// matchIPAM returns, for each recorded range, the live range with the same
// subnet, keeping only the keys the configuration set (the daemon fills in a
// gateway nobody asked for). When a recorded subnet is gone, every live range
// is returned instead, which differs from the recorded ones and shows as
// drift. A daemon that added a range to an IPv6 network isn't drift either:
// only recorded subnets are compared.
func matchIPAM(recorded, live any) any {
	rec, _ := recorded.([]any)
	liveRanges, _ := live.([]any)
	bySubnet := map[string]map[string]any{}
	for _, l := range liveRanges {
		if m, ok := l.(map[string]any); ok {
			if s, ok := m["subnet"].(string); ok {
				bySubnet[s] = m
			}
		}
	}
	out := make([]any, 0, len(rec))
	for _, r := range rec {
		rm, _ := r.(map[string]any)
		subnet, _ := rm["subnet"].(string)
		lm, ok := bySubnet[subnet]
		if !ok {
			return liveRanges
		}
		m := map[string]any{}
		for k := range rm {
			if v, ok := lm[k]; ok {
				m[k] = v
			}
		}
		out = append(out, m)
	}
	return out
}
