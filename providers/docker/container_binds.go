package docker

import (
	"fmt"
	"path/filepath"
	"strings"
)

// containerBind returns the bind Docker records for a `volumes` entry: a
// relative host path ("./data:/data") resolved against the working
// directory, as create does.
func containerBind(v string) string {
	parts := strings.SplitN(v, ":", 2)
	if strings.HasPrefix(parts[0], "./") || strings.HasPrefix(parts[0], "../") {
		if abs, err := filepath.Abs(parts[0]); err == nil {
			parts[0] = abs
		}
	}
	return strings.Join(parts, ":")
}

// secretBind returns the read-only bind create adds for a secret.
func secretBind(file, target string) string {
	abs, err := filepath.Abs(file)
	if err != nil {
		abs = file
	}
	return fmt.Sprintf("%s:%s:ro", abs, target)
}

// stringsOf returns the strings in a JSON-decoded or Go list.
func stringsOf(v any) []string {
	switch l := v.(type) {
	case []string:
		return l
	case []any:
		out := make([]string, 0, len(l))
		for _, e := range l {
			if s, ok := e.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// matchVolumes returns the recorded volumes when the container still has
// every one of them as a bind, otherwise its live binds (drift).
func matchVolumes(recorded, live any) any {
	have := map[string]bool{}
	for _, b := range stringsOf(live) {
		have[b] = true
	}
	for _, v := range stringsOf(recorded) {
		if !have[containerBind(v)] {
			return toAnyList(stringsOf(live))
		}
	}
	return recorded
}

// matchSecrets returns the recorded secrets when each is still bound
// read-only at its target; a missing one is recorded without its file, which
// differs from the configuration and shows as drift.
func matchSecrets(recorded, live any) any {
	have := map[string]bool{}
	for _, b := range stringsOf(live) {
		have[b] = true
	}
	rec, _ := recorded.([]any)
	out := make([]any, len(rec))
	for i, r := range rec {
		out[i] = r
		m, _ := r.(map[string]any)
		file, _ := m["file"].(string)
		target, _ := m["target"].(string)
		if file != "" && !have[secretBind(file, target)] {
			missing := map[string]any{}
			for k, v := range m {
				missing[k] = v
			}
			missing["file"] = ""
			out[i] = missing
		}
	}
	return out
}

// matchLogging returns the recorded logging settings when the live driver
// is the same and has every recorded option, otherwise the live settings.
func matchLogging(recorded, live any) any {
	rec, _ := recorded.(map[string]any)
	lv, _ := live.(map[string]any)
	if rec == nil || lv == nil {
		return live
	}
	if d, _ := rec["driver"].(string); d != "" && d != lv["driver"] {
		return live
	}
	liveOpts, _ := lv["options"].(map[string]string)
	recOpts, _ := rec["options"].(map[string]any)
	for k, v := range recOpts {
		if s, _ := v.(string); liveOpts[k] != s {
			return live
		}
	}
	return recorded
}

func toAnyList(ss []string) []any {
	out := make([]any, len(ss))
	for i, s := range ss {
		out[i] = s
	}
	return out
}
