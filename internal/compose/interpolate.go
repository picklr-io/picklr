package compose

import (
	"bufio"
	"os"
	"strings"
)

// LoadDotEnv reads KEY=VALUE lines from a .env file (comments and blank
// lines skipped, optional quotes removed); a missing file is no error.
func LoadDotEnv(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	env := map[string]string{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		if len(v) >= 2 && (v[0] == '"' && v[len(v)-1] == '"' || v[0] == '\'' && v[len(v)-1] == '\'') {
			v = v[1 : len(v)-1]
		}
		env[strings.TrimSpace(k)] = v
	}
	return env, sc.Err()
}

// Interpolate substitutes ${VAR}, ${VAR:-default}, ${VAR-default},
// ${VAR:?err}, ${VAR?err} and $VAR the way Compose does, with $$ for a
// literal $. lookup reports whether a variable is set. Variables that are
// unset and have no default become "" and are returned in missing.
func Interpolate(s string, lookup func(string) (string, bool)) (out string, missing []string) {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c != '$' || i+1 >= len(s) {
			b.WriteByte(c)
			continue
		}
		next := s[i+1]
		switch {
		case next == '$':
			b.WriteByte('$')
			i++
		case next == '{':
			end := strings.IndexByte(s[i+2:], '}')
			if end < 0 {
				b.WriteString(s[i:])
				return b.String(), missing
			}
			expr := s[i+2 : i+2+end]
			i += 2 + end
			name, op, arg := splitExpr(expr)
			val, set := lookup(name)
			switch op {
			case ":-":
				if !set || val == "" {
					val = arg
				}
			case "-":
				if !set {
					val = arg
				}
			case ":+":
				if set && val != "" {
					val = arg
				} else {
					val = ""
				}
			case "+":
				if set {
					val = arg
				}
			default:
				if !set {
					missing = append(missing, name)
				}
			}
			b.WriteString(val)
		case isNameStart(next):
			j := i + 1
			for j < len(s) && isNameChar(s[j]) {
				j++
			}
			name := s[i+1 : j]
			val, set := lookup(name)
			if !set {
				missing = append(missing, name)
			}
			b.WriteString(val)
			i = j - 1
		default:
			b.WriteByte(c)
		}
	}
	return b.String(), missing
}

func splitExpr(expr string) (name, op, arg string) {
	for i := 0; i < len(expr); i++ {
		switch expr[i] {
		case ':':
			if i+1 < len(expr) && strings.ContainsRune("-?+", rune(expr[i+1])) {
				return expr[:i], expr[i : i+2], expr[i+2:]
			}
		case '-', '?', '+':
			return expr[:i], expr[i : i+1], expr[i+1:]
		}
	}
	return expr, "", ""
}

func isNameStart(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

func isNameChar(c byte) bool { return isNameStart(c) || c >= '0' && c <= '9' }

// interpolateAll applies Interpolate to every string in a decoded YAML
// value, map keys excepted.
func interpolateAll(v any, lookup func(string) (string, bool), missing map[string]bool) any {
	switch t := v.(type) {
	case string:
		s, m := Interpolate(t, lookup)
		for _, n := range m {
			missing[n] = true
		}
		return s
	case map[string]any:
		for k, e := range t {
			t[k] = interpolateAll(e, lookup, missing)
		}
		return t
	case []any:
		for i, e := range t {
			t[i] = interpolateAll(e, lookup, missing)
		}
		return t
	}
	return v
}
