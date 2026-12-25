package docker

import (
	"sort"
	"strings"
)

// containerLinks turns links (alias to container name) into Docker's
// "name:alias" entries, sorted.
func containerLinks(links map[string]string) []string {
	if len(links) == 0 {
		return nil
	}
	out := make([]string, 0, len(links))
	for alias, name := range links {
		out = append(out, name+":"+alias)
	}
	sort.Strings(out)
	return out
}

// liveLinks reads Docker's recorded links ("/<name>:/<container>/<alias>")
// back as alias to container name.
func liveLinks(entries []string) map[string]string {
	out := map[string]string{}
	for _, e := range entries {
		name, target, ok := strings.Cut(e, ":")
		if !ok {
			continue
		}
		alias := target[strings.LastIndex(target, "/")+1:]
		out[alias] = strings.TrimPrefix(name, "/")
	}
	return out
}
