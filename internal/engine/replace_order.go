package engine

import (
	"fmt"

	"github.com/picklr-io/picklr/internal/ir"
)

// destroysFirst reports whether a change replaces an existing resource by
// destroying it before creating its replacement.
func destroysFirst(c *ir.ResourceChange, inState map[string]bool) bool {
	return c.Action == "REPLACE" && inState[c.Address] &&
		(c.Desired == nil || c.Desired.Lifecycle == nil || !c.Desired.Lifecycle.CreateBeforeDestroy)
}

// splitReplacements finds destroy-first replacements that depend on, or are
// depended on by, another destroy-first replacement. Replacing them one at a
// time would destroy a resource while its dependents still exist, so they
// are destroyed first, dependents before dependencies, and then created.
// It returns those destroys, and the changes with the split replacements
// turned into creates (the changes themselves are left alone).
func splitReplacements(changes []*ir.ResourceChange, state *ir.State) (destroys, rest []*ir.ResourceChange) {
	inState := make(map[string]bool)
	for _, r := range state.Resources {
		inState[fmt.Sprintf("%s.%s", r.Type, r.Name)] = true
	}
	replacing := make(map[string]bool)
	for _, c := range changes {
		if destroysFirst(c, inState) {
			replacing[c.Address] = true
		}
	}
	split := make(map[string]bool)
	for _, r := range state.Resources {
		addr := fmt.Sprintf("%s.%s", r.Type, r.Name)
		if !replacing[addr] {
			continue
		}
		for _, dep := range r.Dependencies {
			if replacing[dep] {
				split[addr], split[dep] = true, true
			}
		}
	}
	if len(split) == 0 {
		return nil, changes
	}
	for _, c := range changes {
		if !split[c.Address] {
			rest = append(rest, c)
			continue
		}
		destroys = append(destroys, &ir.ResourceChange{Address: c.Address, Action: "DELETE", Prior: c.Prior})
		create := *c
		create.Action = "CREATE"
		rest = append(rest, &create)
	}
	return destroys, rest
}
