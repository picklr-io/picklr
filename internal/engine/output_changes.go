package engine

import (
	"encoding/json"

	"github.com/picklr-io/picklr/internal/ir"
)

// planOutputChanges compares the configured outputs, resolved against the
// planning state, with the outputs state records. References to resources
// being created or replaced are known after apply.
func planOutputChanges(plan *ir.Plan, cfg *ir.Config, state *ir.State) []*ir.OutputChange {
	pending := map[string]bool{}
	for _, c := range plan.Changes {
		if c.Action == "CREATE" || c.Action == "REPLACE" || c.Action == "READ" {
			pending[c.Address] = true
		}
	}
	sensitive := map[string]bool{}
	for _, list := range [][]string{cfg.SensitiveOutputs, state.SensitiveOutputs} {
		for _, n := range list {
			sensitive[n] = true
		}
	}

	var changes []*ir.OutputChange
	for _, name := range sortedNames(cfg.Outputs) {
		marked, _ := markKnownAfterApply(normalizeValue(cfg.Outputs[name]), pending)
		after := resolveReferences(marked, state)
		before, existed := state.Outputs[name]
		switch {
		case !existed:
			changes = append(changes, &ir.OutputChange{Name: name, Action: "create", After: after, Sensitive: sensitive[name]})
		case !sameJSON(before, after):
			changes = append(changes, &ir.OutputChange{Name: name, Action: "update", Before: before, After: after, Sensitive: sensitive[name]})
		}
	}
	for _, name := range sortedNames(state.Outputs) {
		if _, ok := cfg.Outputs[name]; !ok {
			changes = append(changes, &ir.OutputChange{Name: name, Action: "delete", Before: state.Outputs[name], Sensitive: sensitive[name]})
		}
	}
	return changes
}

// sameJSON reports whether a and b encode to the same JSON.
func sameJSON(a, b any) bool {
	aj, err1 := json.Marshal(normalizeValue(a))
	bj, err2 := json.Marshal(normalizeValue(b))
	return err1 == nil && err2 == nil && string(aj) == string(bj)
}
