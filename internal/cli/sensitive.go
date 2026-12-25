package cli

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/picklr-io/picklr/internal/ir"
)

// sensitiveValue is printed in place of a sensitive value.
const sensitiveValue = "(sensitive value)"

// maskValues returns a copy of values with the named keys masked, or values
// itself when none of them is set.
func maskValues(values map[string]any, keys []string) map[string]any {
	var masked map[string]any
	for _, k := range keys {
		v, ok := values[k]
		if !ok {
			// A path such as outputs.password masks a value inside a map.
			if top, rest, nested := splitPath(k); nested {
				src := values
				if masked != nil {
					src = masked
				}
				if inner, isMap := jsonFriendly(src[top]).(map[string]any); isMap {
					if m := maskValues(inner, []string{rest}); !sameMap(m, inner) {
						if masked == nil {
							masked = copyMap(values)
						}
						masked[top] = m
					}
				}
			}
			continue
		}
		if v == nil {
			continue
		}
		if masked == nil {
			masked = copyMap(values)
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
	c.Providers = maskedProviderSettings(plan.Providers)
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
	if plan.Data != nil {
		c.Data = make([]*ir.DataRead, len(plan.Data))
		for i, d := range plan.Data {
			md := *d
			if d.Resource != nil {
				md.Outputs = maskValues(d.Outputs, d.Resource.SensitiveProperties)
				md.Resource = maskResource(d.Resource, nil)
			}
			c.Data[i] = &md
		}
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
	c.Providers = maskedProviderSettings(s.Providers)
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

func copyMap(values map[string]any) map[string]any {
	c := make(map[string]any, len(values))
	for k, v := range values {
		c[k] = v
	}
	return c
}

// sameMap reports whether a and b are the same map (not just equal).
func sameMap(a, b map[string]any) bool {
	return fmt.Sprintf("%p", a) == fmt.Sprintf("%p", b)
}

// splitPath splits an attribute path at its first step: "outputs.pw" and
// `outputs["p.w"]` give "outputs" and the rest ("pw", "p.w").
func splitPath(path string) (top, rest string, ok bool) {
	if i := strings.IndexAny(path, ".["); i > 0 {
		top, rest = path[:i], path[i:]
		switch {
		case strings.HasPrefix(rest, "."):
			return top, rest[1:], true
		case strings.HasPrefix(rest, `["`) && strings.HasSuffix(rest, `"]`):
			if unq, err := strconv.Unquote(rest[1 : len(rest)-1]); err == nil {
				return top, unq, true
			}
		}
	}
	return "", "", false
}

// secretProviderSetting reports whether a provider setting holds a secret:
// an AWS secret key or a Docker registry password.
func secretProviderSetting(key string) bool {
	return key == "secretKey" || strings.HasPrefix(key, "registryPassword:")
}

// maskedProviderSettings returns a copy of provider settings (by provider
// configuration) with secret settings masked.
func maskedProviderSettings(providers map[string]any) map[string]any {
	if providers == nil {
		return nil
	}
	c := make(map[string]any, len(providers))
	for name, settings := range providers {
		m, ok := jsonFriendly(settings).(map[string]any)
		if !ok {
			c[name] = settings
			continue
		}
		masked := make(map[string]any, len(m))
		for k, v := range m {
			if secretProviderSetting(k) && v != nil {
				v = sensitiveValue
			}
			masked[k] = v
		}
		c[name] = masked
	}
	return c
}
