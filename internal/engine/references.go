package engine

import (
	"fmt"
	"sort"
	"strings"

	"github.com/picklr-io/picklr/internal/ir"
)

// refAttribute returns the attribute a ptr:// reference names.
func refAttribute(ref string) string {
	parts := strings.SplitN(strings.TrimPrefix(ref, "ptr://"), "/", 3)
	if len(parts) < 3 {
		return ""
	}
	return parts[2]
}

// checkReferences reports a ptr:// reference in v (owned by owner, for the
// message) that can't resolve: its resource is in state, isn't about to
// change (pending), and has no such output or input; or, when the resource
// isn't in state either, it isn't pending to be created.
func checkReferences(owner string, v any, state map[string]*ir.ResourceState, pending map[string]bool) error {
	for _, ref := range extractPtrRefs(v) {
		addr := ptrRefToAddr(ref)
		if pending[addr] {
			continue
		}
		res, ok := state[addr]
		if !ok {
			return fmt.Errorf("%s references %s, but %s isn't in state or the configuration", owner, ref, addr)
		}
		attr := refAttribute(ref)
		if _, ok := res.Outputs[attr]; ok {
			continue
		}
		if _, ok := res.Inputs[attr]; ok {
			continue
		}
		return fmt.Errorf("%s references %s, but %s has no attribute %q (it has: %s)", owner, ref, addr, attr, strings.Join(attributeNames(res), ", "))
	}
	return nil
}

// attributeNames lists a resource's outputs and inputs, sorted.
func attributeNames(res *ir.ResourceState) []string {
	seen := map[string]bool{}
	var names []string
	for _, m := range []map[string]any{res.Outputs, res.Inputs} {
		for k := range m {
			if !seen[k] {
				seen[k] = true
				names = append(names, k)
			}
		}
	}
	sort.Strings(names)
	return names
}

// unresolvedReference returns a ptr:// reference left in v after
// resolution, or "".
func unresolvedReference(v any) string {
	if refs := extractPtrRefs(v); len(refs) > 0 {
		return refs[0]
	}
	return ""
}

// checkPlanReferences fails the plan on a reference that can't resolve. A
// resource being created, replaced or updated may gain attributes, so
// references to it aren't checked; apply refuses any that still don't
// resolve. Resources outside a targeted plan, and outputs in one, are
// skipped.
func checkPlanReferences(plan *ir.Plan, cfg *ir.Config, state map[string]*ir.ResourceState, data map[string]*ir.ResourceState, targeted bool) error {
	pending := map[string]bool{}
	inPlan := map[string]bool{}
	for _, c := range plan.Changes {
		inPlan[c.Address] = true
		if c.Action != "DELETE" && c.Action != "NOOP" {
			pending[c.Address] = true
		}
	}
	for _, res := range cfg.Resources {
		addr := resourceAddr(res)
		if !inPlan[addr] && state[addr] == nil {
			continue
		}
		// References to data sources were checked when they were read.
		props, err := substituteData(normalizeValue(res.Properties), data)
		if err != nil {
			return err
		}
		if err := checkReferences(addr, props, state, pending); err != nil {
			return err
		}
	}
	if targeted {
		return nil
	}
	for _, name := range sortedNames(cfg.Outputs) {
		if err := checkReferences("output "+name, cfg.Outputs[name], state, pending); err != nil {
			return err
		}
	}
	return nil
}

func sortedNames(m map[string]any) []string {
	names := make([]string, 0, len(m))
	for k := range m {
		names = append(names, k)
	}
	sort.Strings(names)
	return names
}
