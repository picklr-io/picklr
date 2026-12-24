package engine

import (
	"fmt"
	"sort"
	"strings"

	"github.com/picklr-io/picklr/internal/ir"
)

// preventsDestroy reports whether a configured resource sets
// lifecycle.preventDestroy.
func preventsDestroy(res *ir.Resource) bool {
	return res != nil && res.Lifecycle != nil && res.Lifecycle.PreventDestroy
}

// planProtection lists the configured resources in state whose
// preventDestroy setting differs from the one state records, so apply
// records the new setting even when nothing else about them changes.
func planProtection(resources []*ir.Resource, stateMap map[string]*ir.ResourceState, targetSet map[string]bool) []*ir.ProtectChange {
	var changes []*ir.ProtectChange
	for _, res := range resources {
		addr := resourceAddr(res)
		if targetSet != nil && !targetSet[addr] {
			continue
		}
		prior, ok := stateMap[addr]
		if !ok || prior.PreventDestroy == preventsDestroy(res) {
			continue
		}
		changes = append(changes, &ir.ProtectChange{Address: addr, PreventDestroy: preventsDestroy(res)})
	}
	sort.Slice(changes, func(i, j int) bool { return changes[i].Address < changes[j].Address })
	return changes
}

// checkProtectedDeletes refuses a plan that destroys resources state
// records as protected: preventDestroy holds after a resource leaves the
// configuration, and for picklr destroy, until a configuration that sets
// it to false has been applied.
func checkProtectedDeletes(plan *ir.Plan, stateMap map[string]*ir.ResourceState) error {
	var protected []string
	for _, c := range plan.Changes {
		if c.Action != "DELETE" {
			continue
		}
		if prior, ok := stateMap[c.Address]; ok && prior.PreventDestroy {
			protected = append(protected, c.Address)
		}
	}
	if len(protected) == 0 {
		return nil
	}
	sort.Strings(protected)
	return fmt.Errorf("refusing to destroy %s: preventDestroy is set. Set preventDestroy = false and apply first, or drop them from state without destroying them with `picklr state rm`", strings.Join(protected, ", "))
}
