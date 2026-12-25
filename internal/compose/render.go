package compose

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// Field is one property of a Pkl object, in the order written.
type Field struct {
	Key string
	Val any
}

// Object is a Pkl object body: `key { ... }`, or `new { ... }` in a listing.
type Object []Field

// Listing is a Pkl listing body: one element per line.
type Listing []any

// Mapping is a Pkl mapping of string keys, written in key order.
type Mapping map[string]any

// Raw is Pkl source written as is, e.g. `128.mib` or `2.s`.
type Raw string

// Quote returns s as a Pkl string literal.
func Quote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// identifier reports whether s can be written as a bare Pkl property name.
func identifier(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		if !(r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || i > 0 && r >= '0' && r <= '9') {
			return false
		}
	}
	return true
}

func writeValue(b *strings.Builder, v any, indent string) {
	switch t := v.(type) {
	case string:
		b.WriteString(Quote(t))
	case Raw:
		b.WriteString(string(t))
	case bool:
		b.WriteString(strconv.FormatBool(t))
	case int:
		b.WriteString(strconv.Itoa(t))
	case int64:
		b.WriteString(strconv.FormatInt(t, 10))
	case float64:
		b.WriteString(strconv.FormatFloat(t, 'f', -1, 64))
	case Object:
		b.WriteString("new ")
		writeBody(b, t, indent)
	default:
		panic(fmt.Sprintf("compose: can't write %T", v))
	}
}

// writeBody writes `{ ... }` for an object, listing or mapping.
func writeBody(b *strings.Builder, v any, indent string) {
	inner := indent + "  "
	if isEmpty(v) {
		b.WriteString("{}")
		return
	}
	b.WriteString("{\n")
	switch t := v.(type) {
	case Object:
		for _, f := range t {
			b.WriteString(inner)
			writeField(b, f, inner)
			b.WriteByte('\n')
		}
	case Listing:
		for _, e := range t {
			b.WriteString(inner)
			writeValue(b, e, inner)
			b.WriteByte('\n')
		}
	case Mapping:
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			b.WriteString(inner)
			b.WriteString("[" + Quote(k) + "]")
			switch e := t[k].(type) {
			case Object, Listing, Mapping:
				b.WriteByte(' ')
				writeBody(b, e, inner)
			default:
				b.WriteString(" = ")
				writeValue(b, e, inner)
			}
			b.WriteByte('\n')
		}
	}
	b.WriteString(indent + "}")
}

func writeField(b *strings.Builder, f Field, indent string) {
	key := f.Key
	if !identifier(key) {
		key = "`" + key + "`"
	}
	b.WriteString(key)
	switch t := f.Val.(type) {
	case Object, Listing, Mapping:
		b.WriteByte(' ')
		writeBody(b, t, indent)
	default:
		b.WriteString(" = ")
		writeValue(b, t, indent)
	}
}

// Render writes a Picklr configuration for the project: a header comment,
// any warnings as comments, and the docker block.
func Render(p *Project, amends string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "amends %s\n\n", Quote(amends))
	fmt.Fprintf(&b, "// Converted from the Compose project %q by picklr migrate-from-compose.\n", p.Name)
	if len(p.Skipped) > 0 {
		fmt.Fprintf(&b, "//\n// Services left out (no active profile): %s\n", strings.Join(p.Skipped, ", "))
	}
	if len(p.Warnings) > 0 {
		b.WriteString("//\n// Not converted:\n")
		for _, w := range p.Warnings {
			fmt.Fprintf(&b, "//   - %s\n", w)
		}
	}
	b.WriteByte('\n')
	docker := Object{}
	add := func(key string, entries []Named) {
		if len(entries) == 0 {
			return
		}
		m := Mapping{}
		for _, e := range entries {
			m[e.Name] = e.Body
		}
		docker = append(docker, Field{key, m})
	}
	add("images", p.Images)
	add("networks", p.Networks)
	add("volumes", p.Volumes)
	add("containers", p.Containers)
	if len(p.Imports) > 0 {
		b.WriteString("imports ")
		writeBody(&b, p.Imports, "")
		b.WriteString("\n\n")
	}
	b.WriteString("docker ")
	writeBody(&b, docker, "")
	b.WriteByte('\n')
	return b.String()
}

func isEmpty(v any) bool {
	switch t := v.(type) {
	case Object:
		return len(t) == 0
	case Listing:
		return len(t) == 0
	case Mapping:
		return len(t) == 0
	}
	return false
}
