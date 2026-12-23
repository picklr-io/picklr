package engine

import (
	"sort"
	"strings"

	"github.com/picklr-io/picklr/internal/ir"
)

// KnownAfterApply stands in, when planning, for a reference to a resource
// that is being created or replaced: its new value is only known once that
// resource has been applied.
const KnownAfterApply = "(known after apply)"

// markKnownAfterApply returns v with every ptr:// reference to a resource in
// pending replaced by KnownAfterApply, and whether any was.
func markKnownAfterApply(v any, pending map[string]bool) (any, bool) {
	switch val := v.(type) {
	case string:
		if strings.HasPrefix(val, "ptr://") && pending[ptrRefToAddr(val)] {
			return KnownAfterApply, true
		}
		return val, false
	case map[string]any:
		out := make(map[string]any, len(val))
		marked := false
		for k, item := range val {
			var m bool
			out[k], m = markKnownAfterApply(item, pending)
			marked = marked || m
		}
		return out, marked
	case map[any]any:
		out := make(map[any]any, len(val))
		marked := false
		for k, item := range val {
			var m bool
			out[k], m = markKnownAfterApply(item, pending)
			marked = marked || m
		}
		return out, marked
	case []any:
		out := make([]any, len(val))
		marked := false
		for i, item := range val {
			var m bool
			out[i], m = markKnownAfterApply(item, pending)
			marked = marked || m
		}
		return out, marked
	}
	return v, false
}

// pendingAttributes lists the top-level properties of props that reference a
// resource in pending, sorted, with props as planned: those references
// replaced by KnownAfterApply.
func pendingAttributes(props map[string]any, pending map[string]bool) (map[string]any, []string) {
	if len(pending) == 0 {
		return props, nil
	}
	planned := make(map[string]any, len(props))
	var attrs []string
	for k, v := range props {
		var marked bool
		planned[k], marked = markKnownAfterApply(v, pending)
		if marked {
			attrs = append(attrs, k)
		}
	}
	sort.Strings(attrs)
	return planned, attrs
}

// markDiffKnownAfterApply records attrs, whose recorded inputs look
// unchanged, as updates to their planned values, holding KnownAfterApply.
func markDiffKnownAfterApply(diff map[string]*ir.PropertyDiff, prior, planned map[string]any, attrs []string) map[string]*ir.PropertyDiff {
	if diff == nil {
		diff = make(map[string]*ir.PropertyDiff)
	}
	for _, a := range attrs {
		if _, ok := diff[a]; ok {
			continue
		}
		diff[a] = &ir.PropertyDiff{Before: prior[a], After: planned[a], Action: "update"}
	}
	return diff
}
