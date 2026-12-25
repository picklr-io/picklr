package docker

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/moby/moby/api/types/mount"
)

// MountConfig is one mount (Container.pkl Mount).
type MountConfig struct {
	Type      string `json:"type"`
	Source    string `json:"source,omitempty"`
	Target    string `json:"target"`
	ReadOnly  bool   `json:"readOnly,omitempty"`
	TmpfsSize int64  `json:"tmpfsSize,omitempty"`
}

// hostPath resolves a relative bind source (./ or ../) against the working
// directory, as volumes strings are.
func hostPath(source string) string {
	if strings.HasPrefix(source, "./") || strings.HasPrefix(source, "../") {
		if abs, err := filepath.Abs(source); err == nil {
			return abs
		}
	}
	return source
}

// containerMounts converts the configured mounts for the HostConfig.
func containerMounts(mounts []MountConfig) ([]mount.Mount, error) {
	var out []mount.Mount
	for _, m := range mounts {
		mm := mount.Mount{Type: mount.Type(m.Type), Target: m.Target, ReadOnly: m.ReadOnly}
		switch mm.Type {
		case mount.TypeBind:
			mm.Source = hostPath(m.Source)
		case mount.TypeVolume:
			mm.Source = m.Source
		case mount.TypeTmpfs:
			if m.Source != "" {
				return nil, fmt.Errorf("tmpfs mount at %s takes no source", m.Target)
			}
			if m.TmpfsSize > 0 {
				mm.TmpfsOptions = &mount.TmpfsOptions{SizeBytes: m.TmpfsSize}
			}
		default:
			return nil, fmt.Errorf("mount at %s: unknown type %q", m.Target, m.Type)
		}
		if mm.Type != mount.TypeTmpfs && mm.Source == "" {
			return nil, fmt.Errorf("%s mount at %s needs a source", m.Type, m.Target)
		}
		out = append(out, mm)
	}
	return out, nil
}

// liveMounts returns a container's configured mounts in the shape mounts
// records them.
func liveMounts(mounts []mount.Mount) []any {
	out := []any{}
	for _, m := range mounts {
		e := map[string]any{"type": string(m.Type), "target": m.Target}
		if m.Source != "" {
			e["source"] = m.Source
		}
		if m.ReadOnly {
			e["readOnly"] = true
		}
		if m.TmpfsOptions != nil && m.TmpfsOptions.SizeBytes > 0 {
			e["tmpfsSize"] = float64(m.TmpfsOptions.SizeBytes)
		}
		out = append(out, e)
	}
	return out
}

// matchMounts returns the recorded mounts when each has a live mount at the
// same target with the same type, source (a relative bind source resolved),
// read-only flag and tmpfs size; otherwise the live mounts, which differ from
// the recorded ones and show as drift.
func matchMounts(recorded, live any) any {
	rec, _ := recorded.([]any)
	liveList, _ := live.([]any)
	byTarget := map[string]map[string]any{}
	for _, l := range liveList {
		if m, ok := l.(map[string]any); ok {
			if t, ok := m["target"].(string); ok {
				byTarget[t] = m
			}
		}
	}
	for _, r := range rec {
		rm, _ := r.(map[string]any)
		target, _ := rm["target"].(string)
		lm, ok := byTarget[target]
		if !ok || rm["type"] != lm["type"] {
			return liveList
		}
		src, _ := rm["source"].(string)
		if rm["type"] == "bind" {
			src = hostPath(src)
		}
		liveSrc, _ := lm["source"].(string)
		if src != liveSrc || (rm["readOnly"] == true) != (lm["readOnly"] == true) ||
			toFloat(rm["tmpfsSize"]) != toFloat(lm["tmpfsSize"]) {
			return liveList
		}
	}
	return recorded
}
