package compose

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// replicaNames returns the names of a service's containers: container_name,
// or <project>-<service>-1 ... -N for scale or deploy.replicas, as Compose
// names them.
func (p *Project) replicaNames(svc string, m map[string]any) []string {
	n := 1
	for _, v := range []any{asMap(m["deploy"])["replicas"], m["scale"]} {
		if v == nil {
			continue
		}
		if r, err := strconv.Atoi(str(v)); err == nil && r >= 1 {
			n = r
		} else {
			p.warn("services.%s replicas %q (one container is created)", svc, str(v))
		}
	}
	if name := str(m["container_name"]); name != "" {
		if n > 1 {
			p.warn("services.%s has container_name and %d replicas; Compose refuses this, so one container is created", svc, n)
		}
		return []string{name}
	}
	names := make([]string, n)
	for i := range names {
		names[i] = fmt.Sprintf("%s-%s-%d", p.Name, svc, i+1)
	}
	return names
}

// hostPorts reports whether a container body publishes a fixed host port.
func hostPorts(body Object) bool {
	for _, f := range body {
		if f.Key != "publish" {
			continue
		}
		pub, _ := f.Val.(Listing)
		for _, e := range pub {
			obj, _ := e.(Object)
			for _, pf := range obj {
				if pf.Key == "hostPort" {
					return true
				}
			}
		}
	}
	return false
}

var volumeNameRe = regexp.MustCompile(`[^a-zA-Z0-9_.-]+`)

// anonymousVolume creates a Picklr-managed volume for an anonymous volume
// (Compose makes one with a random name), named after the project, service
// and path, and returns the key convertMounts looks up.
func (p *Project) anonymousVolume(svc, target string) string {
	name := fmt.Sprintf("%s_%s_%s", p.Name, svc, strings.Trim(volumeNameRe.ReplaceAllString(target, "-"), "-"))
	if _, ok := p.volumeNames[name]; !ok {
		p.volumeNames[name] = name
		p.Volumes = append(p.Volumes, Named{name, Object{}})
		sort.Slice(p.Volumes, func(i, j int) bool { return p.Volumes[i].Name < p.Volumes[j].Name })
		note := ""
		if n := len(p.replicas[svc]); n > 1 {
			note = fmt.Sprintf(", shared by its %d replicas", n)
		}
		p.warn("services.%s.volumes anonymous volume at %s became the volume %s%s (with --import, data in Compose's anonymous volume isn't carried over)", svc, target, name, note)
	}
	return name
}
