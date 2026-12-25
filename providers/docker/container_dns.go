package docker

import (
	"fmt"
	"net/netip"
	"sort"
	"strings"

	"github.com/moby/moby/api/types/container"
)

// applyDNS sets the container's DNS servers, search domains and extra hosts.
func applyDNS(hc *container.HostConfig, desired ContainerConfig) error {
	for _, s := range desired.DNS {
		addr, err := netip.ParseAddr(s)
		if err != nil {
			return fmt.Errorf("invalid dns server %q: %w", s, err)
		}
		hc.DNS = append(hc.DNS, addr)
	}
	hc.DNSSearch = desired.DNSSearch
	hc.DNSOptions = desired.DNSOptions
	hosts := make([]string, 0, len(desired.ExtraHosts))
	for host, addr := range desired.ExtraHosts {
		if addr != "host-gateway" {
			if _, err := netip.ParseAddr(addr); err != nil {
				return fmt.Errorf("invalid address %q for extra host %s: %w", addr, host, err)
			}
		}
		hosts = append(hosts, host+":"+addr)
	}
	sort.Strings(hosts)
	if len(hosts) > 0 {
		hc.ExtraHosts = hosts
	}
	return nil
}

// liveExtraHosts returns a container's extra hosts as hostname to address.
func liveExtraHosts(entries []string) map[string]string {
	out := map[string]string{}
	for _, e := range entries {
		// "host:addr", where an IPv6 address holds colons too.
		if host, addr, ok := strings.Cut(e, ":"); ok {
			out[host] = addr
		}
	}
	return out
}

// matchAddresses compares DNS server lists as addresses, so "1.1.1.1" and a
// differently written IPv6 address match their live forms.
func matchAddresses(recorded, live any) any {
	rec, _ := recorded.([]any)
	norm := make([]any, len(rec))
	for i, r := range rec {
		s, _ := r.(string)
		if a, err := netip.ParseAddr(s); err == nil {
			s = a.String()
		}
		norm[i] = s
	}
	if got := containsAll(norm, live); fmt.Sprint(got) == fmt.Sprint(norm) {
		return recorded
	}
	return containsAll(norm, live)
}
