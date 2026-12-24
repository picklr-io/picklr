package engine

import (
	"fmt"
	"sort"

	"github.com/picklr-io/picklr/internal/ir"
)

// expandTargets turns --target values into resource addresses. A target is
// an exact address, a resource type or a glob pattern (ir.MatchAddress),
// matched against the configuration and state; one that matches nothing is
// an error, so a typo doesn't quietly plan nothing.
func expandTargets(targets []string, config []*ir.Resource, state *ir.State) ([]string, error) {
	if len(targets) == 0 {
		return nil, nil
	}
	seen := map[string]bool{}
	var out []string
	add := func(addr string) {
		if !seen[addr] {
			seen[addr] = true
			out = append(out, addr)
		}
	}
	for _, t := range targets {
		var matched []string
		for _, r := range config {
			if ir.MatchAddress(t, r.Type, r.Name) {
				matched = append(matched, resourceAddr(r))
			}
		}
		for _, r := range state.Resources {
			if ir.MatchAddress(t, r.Type, r.Name) {
				matched = append(matched, r.Address())
			}
		}
		if len(matched) == 0 {
			return nil, fmt.Errorf("target %q matches no resource in the configuration or state", t)
		}
		sort.Strings(matched)
		for _, addr := range matched {
			add(addr)
		}
	}
	return out, nil
}
