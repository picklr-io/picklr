package compose

import (
	"fmt"
	"strconv"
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
