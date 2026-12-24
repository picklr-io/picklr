package engine

import "github.com/picklr-io/picklr/internal/ir"

// markSensitive flags the diffs of sensitive properties, so renderers mask
// them: properties the desired resource declares sensitive and inputs state
// recorded as sensitive (which keeps a delete, or a property that stopped
// being sensitive, masked until it is applied). Prior resources carry the
// recorded names too.
func markSensitive(plan *ir.Plan, state *ir.State) {
	recorded := map[string][]string{}
	if state != nil {
		for _, r := range state.Resources {
			if len(r.Sensitive) > 0 {
				recorded[r.Address()] = r.Sensitive
			}
		}
	}
	for _, c := range plan.Changes {
		keys := map[string]bool{}
		if c.Desired != nil {
			for _, k := range c.Desired.SensitiveProperties {
				keys[k] = true
			}
		}
		for _, k := range recorded[c.Address] {
			keys[k] = true
		}
		if c.Prior != nil && len(recorded[c.Address]) > 0 {
			c.Prior.SensitiveProperties = recorded[c.Address]
		}
		for k, d := range c.Diff {
			if keys[k] {
				d.Sensitive = true
			}
		}
	}
}
