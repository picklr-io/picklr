package engine

import (
	"fmt"
	"strings"

	"github.com/picklr-io/picklr/internal/ir"
)

// MoveResource moves the resource at from to the address to in state,
// keeping the real resource, and rewrites what other resources recorded
// about it (their dependencies and ptr:// references in their inputs), so
// they don't plan an update for the new name. It reports whether from was
// in state; moving onto an address already in state is an error.
func MoveResource(state *ir.State, from, to string) (bool, error) {
	toType, toName, err := ir.ParseAddress(to)
	if err != nil {
		return false, err
	}
	fromType, fromName, err := ir.ParseAddress(from)
	if err != nil {
		return false, err
	}
	var moving, taken *ir.ResourceState
	for _, r := range state.Resources {
		switch r.Address() {
		case to:
			taken = r
		case from:
			moving = r
		}
	}
	if moving == nil {
		return false, nil
	}
	if taken != nil {
		return false, fmt.Errorf("can't move %s to %s: %s is already in state", from, to, to)
	}
	moving.Type, moving.Name = toType, toName

	oldRef := "ptr://" + fromType + "/" + fromName + "/"
	newRef := "ptr://" + toType + "/" + toName + "/"
	for _, r := range state.Resources {
		for i, dep := range r.Dependencies {
			if dep == from {
				r.Dependencies[i] = to
			}
		}
		if inputs, ok := renameRefs(r.Inputs, oldRef, newRef).(map[string]any); ok && r.Inputs != nil {
			r.Inputs = inputs
		}
	}
	return true, nil
}

// renameRefs returns v with ptr:// references starting with oldRef
// pointed at newRef instead.
func renameRefs(v any, oldRef, newRef string) any {
	switch val := v.(type) {
	case string:
		if strings.HasPrefix(val, oldRef) {
			return newRef + strings.TrimPrefix(val, oldRef)
		}
		return val
	case map[string]any:
		out := make(map[string]any, len(val))
		for k, item := range val {
			out[k] = renameRefs(item, oldRef, newRef)
		}
		return out
	case map[any]any:
		out := make(map[any]any, len(val))
		for k, item := range val {
			out[k] = renameRefs(item, oldRef, newRef)
		}
		return out
	case []any:
		out := make([]any, len(val))
		for i, item := range val {
			out[i] = renameRefs(item, oldRef, newRef)
		}
		return out
	}
	return v
}

// ForgetResource drops the resource at addr from state, leaving the real
// resource alone, and reports whether it was there.
func ForgetResource(state *ir.State, addr string) bool {
	for i, r := range state.Resources {
		if r.Address() == addr {
			state.Resources = append(state.Resources[:i], state.Resources[i+1:]...)
			return true
		}
	}
	return false
}
