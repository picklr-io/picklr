package cli

import "github.com/picklr-io/picklr/internal/ir"

// sensitiveValue is printed in place of a sensitive value.
const sensitiveValue = "(sensitive value)"

// maskValues returns a copy of values with the named keys masked, or values
// itself when none of them is set.
func maskValues(values map[string]any, keys []string) map[string]any {
	var masked map[string]any
	for _, k := range keys {
		if v, ok := values[k]; !ok || v == nil {
			continue
		}
		if masked == nil {
			masked = make(map[string]any, len(values))
			for kk, vv := range values {
				masked[kk] = vv
			}
		}
		masked[k] = sensitiveValue
	}
	if masked == nil {
		return values
	}
	return masked
}

// maskResource returns a copy of res with its sensitive properties masked.
func maskResource(res *ir.Resource, extra []string) *ir.Resource {
	if res == nil {
		return nil
	}
	keys := append(append([]string{}, res.SensitiveProperties...), extra...)
	if len(keys) == 0 {
		return res
	}
	c := *res
	c.Properties = maskValues(res.Properties, keys)
	return &c
}

// maskedPlan returns a copy of plan for display, with sensitive values
// masked. Saved plans keep the real values: apply needs them.
func maskedPlan(plan *ir.Plan) *ir.Plan {
	if plan == nil {
		return nil
	}
	c := *plan
	c.Outputs = maskValues(plan.Outputs, plan.SensitiveOutputs)
	c.RefreshedState = maskedState(plan.RefreshedState)
	c.OutputChanges = make([]*ir.OutputChange, len(plan.OutputChanges))
	for i, oc := range plan.OutputChanges {
		m := *oc
		if m.Sensitive {
			if m.Before != nil {
				m.Before = sensitiveValue
			}
			if m.After != nil {
				m.After = sensitiveValue
			}
		}
		c.OutputChanges[i] = &m
	}
	c.Imports = make([]*ir.PlannedImport, len(plan.Imports))
	for i, imp := range plan.Imports {
		c.Imports[i] = &ir.PlannedImport{ID: imp.ID, Resource: maskResource(imp.Resource, nil)}
	}
	c.Changes = make([]*ir.ResourceChange, len(plan.Changes))
	for i, ch := range plan.Changes {
		var flagged []string
		for k, d := range ch.Diff {
			if d.Sensitive {
				flagged = append(flagged, k)
			}
		}
		mc := *ch
		mc.Desired = maskResource(ch.Desired, flagged)
		mc.Prior = maskResource(ch.Prior, flagged)
		if len(flagged) > 0 {
			mc.Diff = make(map[string]*ir.PropertyDiff, len(ch.Diff))
			for k, d := range ch.Diff {
				if d.Sensitive {
					md := *d
					if md.Before != nil {
						md.Before = sensitiveValue
					}
					if md.After != nil {
						md.After = sensitiveValue
					}
					d = &md
				}
				mc.Diff[k] = d
			}
		}
		c.Changes[i] = &mc
	}
	return &c
}

// maskedResourceState returns a copy of res with its sensitive inputs
// masked, and outputs of the same name, which providers often echo.
func maskedResourceState(res *ir.ResourceState) *ir.ResourceState {
	c := *res
	c.Inputs = friendlyMap(maskValues(res.Inputs, res.Sensitive))
	c.Outputs = friendlyMap(maskValues(res.Outputs, res.Sensitive))
	return &c
}

// friendlyMap converts nested Pkl maps in m so it marshals as JSON.
func friendlyMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	return jsonFriendly(m).(map[string]any)
}

// maskedState returns a copy of s for display, with sensitive inputs masked.
func maskedState(s *ir.State) *ir.State {
	if s == nil {
		return nil
	}
	c := *s
	c.Outputs = maskValues(s.Outputs, s.SensitiveOutputs)
	c.Resources = make([]*ir.ResourceState, len(s.Resources))
	for i, r := range s.Resources {
		c.Resources[i] = maskedResourceState(r)
	}
	if s.Data != nil {
		c.Data = make([]*ir.ResourceState, len(s.Data))
		for i, d := range s.Data {
			c.Data[i] = maskedResourceState(d)
		}
	}
	return &c
}

// isSensitive reports whether key is one of the sensitive names.
func isSensitive(keys []string, key string) bool {
	for _, k := range keys {
		if k == key {
			return true
		}
	}
	return false
}
