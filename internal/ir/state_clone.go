package ir

// Clone returns a deep copy of the state, so it can be written while the
// original keeps changing.
func (s *State) Clone() *State {
	if s == nil {
		return nil
	}
	c := *s
	c.Resources = cloneResources(s.Resources)
	c.Data = cloneResources(s.Data)
	c.Outputs = cloneMap(s.Outputs)
	c.Providers = cloneMap(s.Providers)
	c.SensitiveOutputs = append([]string(nil), s.SensitiveOutputs...)
	return &c
}

// Clone returns a deep copy of the resource state.
func (r *ResourceState) Clone() *ResourceState {
	if r == nil {
		return nil
	}
	c := *r
	c.Inputs = cloneMap(r.Inputs)
	c.Outputs = cloneMap(r.Outputs)
	c.Dependencies = append([]string(nil), r.Dependencies...)
	c.Sensitive = append([]string(nil), r.Sensitive...)
	return &c
}

func cloneResources(rs []*ResourceState) []*ResourceState {
	if rs == nil {
		return nil
	}
	out := make([]*ResourceState, len(rs))
	for i, r := range rs {
		out[i] = r.Clone()
	}
	return out
}

func cloneMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = cloneValue(v)
	}
	return out
}

func cloneValue(v any) any {
	switch t := v.(type) {
	case map[string]any:
		return cloneMap(t)
	case map[any]any:
		out := make(map[any]any, len(t))
		for k, v := range t {
			out[k] = cloneValue(v)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, v := range t {
			out[i] = cloneValue(v)
		}
		return out
	case []string:
		return append([]string(nil), t...)
	default:
		return v
	}
}
