package engine

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strconv"
	"strings"

	"github.com/picklr-io/picklr/internal/ir"
)

// pathSegment is one step into a nested value: a map key, or a list index
// when index >= 0.
type pathSegment struct {
	key   string
	index int
}

// parseAttributePath splits a reference's attribute into steps:
// `tags.Name`, `ids[0]` and `tags["app.kubernetes.io/name"]`.
func parseAttributePath(attr string) ([]pathSegment, error) {
	var segs []pathSegment
	i := 0
	readName := func() string {
		start := i
		for i < len(attr) && attr[i] != '.' && attr[i] != '[' {
			i++
		}
		return attr[start:i]
	}
	name := readName()
	if name == "" {
		return nil, fmt.Errorf("attribute %q doesn't start with a name", attr)
	}
	segs = append(segs, pathSegment{key: name, index: -1})
	for i < len(attr) {
		switch attr[i] {
		case '.':
			i++
			key := readName()
			if key == "" {
				return nil, fmt.Errorf("attribute %q has an empty key after '.'", attr)
			}
			segs = append(segs, pathSegment{key: key, index: -1})
		case '[':
			end := strings.IndexByte(attr[i:], ']')
			if end < 0 {
				return nil, fmt.Errorf("attribute %q has an unclosed '['", attr)
			}
			inner := attr[i+1 : i+end]
			i += end + 1
			if unq, err := strconv.Unquote(inner); err == nil && strings.HasPrefix(inner, `"`) {
				segs = append(segs, pathSegment{key: unq, index: -1})
				continue
			}
			n, err := strconv.Atoi(inner)
			if err != nil || n < 0 {
				return nil, fmt.Errorf("attribute %q: [%s] is neither an index nor a quoted key", attr, inner)
			}
			segs = append(segs, pathSegment{index: n})
		default:
			return nil, fmt.Errorf("attribute %q: unexpected %q", attr, attr[i])
		}
	}
	return segs, nil
}

// lookupIn finds attr in m: an attribute named exactly attr, or else a
// path into nested maps and lists.
func lookupIn(m map[string]any, attr string) (any, bool) {
	if v, ok := m[attr]; ok {
		return v, true
	}
	segs, err := parseAttributePath(attr)
	if err != nil || len(segs) < 2 {
		return nil, false
	}
	var cur any = m
	for _, seg := range segs {
		switch c := generic(cur).(type) {
		case map[string]any:
			if seg.index >= 0 {
				return nil, false
			}
			v, ok := c[seg.key]
			if !ok {
				return nil, false
			}
			cur = v
		case []any:
			if seg.index < 0 || seg.index >= len(c) {
				return nil, false
			}
			cur = c[seg.index]
		default:
			return nil, false
		}
	}
	return cur, true
}

// generic converts typed maps and slices (such as map[string]string from
// decoded configuration) to map[string]any and []any.
func generic(v any) any {
	v = normalizeValue(v)
	switch v.(type) {
	case map[string]any, []any, nil:
		return v
	}
	if k := reflect.ValueOf(v).Kind(); k != reflect.Map && k != reflect.Slice {
		return v
	}
	data, err := json.Marshal(v)
	if err != nil {
		return v
	}
	var out any
	if err := json.Unmarshal(data, &out); err != nil {
		return v
	}
	return out
}

// lookupAttribute finds a referenced attribute of a resource (or data
// source) in its outputs, then its inputs.
func lookupAttribute(res *ir.ResourceState, attr string) (any, bool) {
	if v, ok := lookupIn(res.Outputs, attr); ok {
		return v, true
	}
	return lookupIn(res.Inputs, attr)
}
