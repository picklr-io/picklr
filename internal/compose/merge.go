package compose

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// OverrideFiles are the files Compose loads on top of the main file when no
// file is named, in its order.
var OverrideFiles = []string{"compose.override.yaml", "compose.override.yml", "docker-compose.override.yaml", "docker-compose.override.yml"}

// FindOverride returns the override file beside main that Compose would load
// with it, or "".
func FindOverride(main string) string {
	dir := filepath.Dir(main)
	for _, f := range OverrideFiles {
		p := filepath.Join(dir, f)
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

// mergeDocs merges Compose documents in order, later ones overriding earlier
// ones, following the Compose specification's merge rules.
func mergeDocs(docs []map[string]any) map[string]any {
	out := map[string]any{}
	for _, doc := range docs {
		for k, v := range doc {
			switch k {
			case "services":
				out[k] = mergeServices(asMap(out[k]), asMap(v))
			default:
				out[k] = mergeValue(out[k], v)
			}
		}
	}
	return out
}

func mergeServices(base, over map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range base {
		out[k] = v
	}
	for name, svc := range over {
		if b := asMap(out[name]); b != nil {
			out[name] = mergeService(b, asMap(svc))
		} else {
			out[name] = svc
		}
	}
	return out
}

// mergeService merges one service definition over another.
func mergeService(base, over map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range base {
		out[k] = v
	}
	for k, v := range over {
		b, ok := out[k]
		if !ok || b == nil {
			out[k] = v
			continue
		}
		switch k {
		case "command", "entrypoint", "image", "env_file":
			// Replaced as a whole.
			out[k] = v
		case "environment", "labels", "extra_hosts", "sysctls", "annotations":
			out[k] = mergeMaps(keyValueMap(b), keyValueMap(v))
		case "networks", "depends_on":
			out[k] = mergeMaps(namedMap(b), namedMap(v))
		case "volumes":
			out[k] = mergeKeyed(asList(b), asList(v), volumeTarget)
		case "devices":
			out[k] = mergeKeyed(asList(b), asList(v), deviceTarget)
		case "secrets", "configs":
			out[k] = mergeKeyed(asList(b), asList(v), secretSource)
		case "build":
			out[k] = mergeBuild(b, v)
		case "healthcheck":
			hc := mergeValue(b, v)
			if m, ok := hc.(map[string]any); ok {
				if t, ok := asMap(v)["test"]; ok {
					m["test"] = t
				}
			}
			out[k] = hc
		default:
			out[k] = mergeValue(b, v)
		}
	}
	return out
}

func mergeBuild(base, over any) any {
	b, o := asMap(base), asMap(over)
	if b == nil {
		b = map[string]any{"context": str(base)}
	}
	if o == nil {
		o = map[string]any{"context": str(over)}
	}
	out := map[string]any{}
	for k, v := range b {
		out[k] = v
	}
	for k, v := range o {
		if k == "args" || k == "labels" {
			out[k] = mergeMaps(keyValueMap(out[k]), keyValueMap(v))
			continue
		}
		out[k] = mergeValue(out[k], v)
	}
	return out
}

// mergeValue merges maps recursively, appends lists without duplicates and
// replaces anything else.
func mergeValue(base, over any) any {
	switch o := over.(type) {
	case map[string]any:
		if b := asMap(base); b != nil {
			return mergeMaps(b, o)
		}
	case []any:
		if b, ok := base.([]any); ok {
			out := append([]any{}, b...)
			seen := map[string]bool{}
			for _, e := range b {
				seen[fmt.Sprint(e)] = true
			}
			for _, e := range o {
				if !seen[fmt.Sprint(e)] {
					out = append(out, e)
					seen[fmt.Sprint(e)] = true
				}
			}
			return out
		}
	}
	return over
}

func mergeMaps(base, over map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range base {
		out[k] = v
	}
	for k, v := range over {
		out[k] = mergeValue(out[k], v)
	}
	return out
}

// keyValueMap normalizes a map or a list of "k=v" entries into a map.
func keyValueMap(v any) map[string]any {
	if m := asMap(v); m != nil {
		return m
	}
	out := map[string]any{}
	for _, e := range asList(v) {
		k, val, ok := strings.Cut(str(e), "=")
		if ok {
			out[k] = val
		} else {
			out[k] = nil
		}
	}
	return out
}

// namedMap normalizes a list of names or a map keyed by name into a map.
func namedMap(v any) map[string]any {
	if m := asMap(v); m != nil {
		return m
	}
	out := map[string]any{}
	for _, e := range asList(v) {
		out[str(e)] = nil
	}
	return out
}

// mergeKeyed merges two lists whose entries are identified by key: an entry
// of over replaces the base entry with the same key, others are appended.
func mergeKeyed(base, over []any, key func(any) string) []any {
	out := append([]any{}, base...)
	index := map[string]int{}
	for i, e := range out {
		index[key(e)] = i
	}
	for _, e := range over {
		k := key(e)
		if i, ok := index[k]; ok {
			out[i] = e
			continue
		}
		index[k] = len(out)
		out = append(out, e)
	}
	return out
}

func volumeTarget(v any) string {
	if m := asMap(v); m != nil {
		return str(m["target"])
	}
	parts := strings.Split(str(v), ":")
	if len(parts) == 1 {
		return parts[0]
	}
	return parts[1]
}

func deviceTarget(v any) string {
	if m := asMap(v); m != nil {
		if t := str(m["target"]); t != "" {
			return t
		}
		return str(m["source"])
	}
	parts := strings.Split(str(v), ":")
	if len(parts) == 1 {
		return parts[0]
	}
	return parts[1]
}

func secretSource(v any) string {
	if m := asMap(v); m != nil {
		return str(m["source"])
	}
	return str(v)
}
