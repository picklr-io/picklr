package engine

import "github.com/picklr-io/picklr/internal/ir"

// withIgnoredChanges returns res with each attribute named in
// lifecycle.ignoreChanges set to the value state records for it, so a change
// to an ignored attribute never causes or takes part in an update or a
// replacement, and apply records the value already there. Drift stored by
// refresh is kept the same way. Resources not yet in state are unchanged.
func withIgnoredChanges(res *ir.Resource, prior *ir.ResourceState) *ir.Resource {
	if prior == nil || res.Lifecycle == nil || len(res.Lifecycle.IgnoreChanges) == 0 {
		return res
	}
	recorded := prior.Inputs
	if recorded == nil {
		recorded = prior.Outputs
	}
	props := make(map[string]any, len(res.Properties))
	for k, v := range res.Properties {
		props[k] = v
	}
	for _, attr := range res.Lifecycle.IgnoreChanges {
		if v, ok := recorded[attr]; ok {
			props[attr] = v
		} else {
			delete(props, attr)
		}
	}
	planned := *res
	planned.Properties = props
	return &planned
}
