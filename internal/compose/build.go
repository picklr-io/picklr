package compose

import (
	"strings"
)

// convertBuild turns a service's build section into a docker_image the
// container runs. The image is named like Compose names it: the service's
// image, else <project>-<service>. It returns the container's image and
// whether a docker_image builds it, which the container then depends on.
// (A ptr:// reference can't name an image with a registry path.)
func (p *Project) convertBuild(svc, image string, build any) (string, bool) {
	name := image
	if name == "" {
		name = p.Name + "-" + svc
	}
	m := asMap(build)
	if m == nil {
		m = map[string]any{"context": str(build)}
	}
	ctx := str(m["context"])
	if ctx == "" {
		ctx = "."
	}
	body := Object{{"buildContext", ctx}}
	if d := str(m["dockerfile"]); d != "" && d != "Dockerfile" {
		body = append(body, Field{"dockerfile", d})
	}
	if args := keyValues(m["args"]); len(args) > 0 {
		body = append(body, Field{"buildArgs", args})
	}
	if l := keyValues(m["labels"]); len(l) > 0 {
		body = append(body, Field{"labels", l})
	}
	if t := str(m["target"]); t != "" {
		body = append(body, Field{"target", t})
	}
	if plats := asStrings(m["platforms"]); len(plats) == 1 {
		body = append(body, Field{"platform", plats[0]})
	} else if len(plats) > 1 {
		p.warn("services.%s.build.platforms (several platforms)", svc)
	}
	if tags := asStrings(m["tags"]); len(tags) > 0 {
		body = append(body, Field{"tags", toListing(tags)})
	}
	if isTrue(m["no_cache"]) {
		body = append(body, Field{"noCache", true})
	}
	if isTrue(m["pull"]) {
		body = append(body, Field{"pull", true})
	}
	if c := asStrings(m["cache_from"]); len(c) > 0 {
		body = append(body, Field{"cacheFrom", toListing(c)})
	}
	if n := str(m["network"]); n != "" {
		body = append(body, Field{"network", n})
	}
	if hosts := extraHosts(m["extra_hosts"]); len(hosts) > 0 {
		body = append(body, Field{"extraHosts", hosts})
	}
	if v := m["shm_size"]; v != nil {
		if size, ok := dataSize(v); ok {
			body = append(body, Field{"shmSize", size})
		} else {
			p.warn("services.%s.build.shm_size %q", svc, str(v))
		}
	}
	for _, k := range sortedKeys(m) {
		switch k {
		case "context", "dockerfile", "args", "labels", "target", "platforms", "tags",
			"no_cache", "pull", "cache_from", "network", "extra_hosts", "shm_size":
		default:
			p.warn("services.%s.build.%s", svc, k)
		}
	}
	if strings.Contains(ctx, "://") || strings.HasPrefix(ctx, "git@") {
		p.warn("services.%s.build.context %s is remote; only local directories can be built", svc, ctx)
		return name, false
	}
	p.Images = append(p.Images, Named{name, body})
	return name, true
}

// ImportExisting adds an imports entry for every resource the project
// creates that exists already, so the first apply adopts what Compose made
// instead of failing to create it. exists reports whether a resource of the
// type (docker_container, docker_network, docker_volume, docker_image) has
// the name.
func (p *Project) ImportExisting(exists func(resourceType, name string) bool) {
	for _, g := range []struct {
		typ     string
		entries []Named
	}{
		{"docker_image", p.Images},
		{"docker_network", p.Networks},
		{"docker_volume", p.Volumes},
		{"docker_container", p.Containers},
	} {
		for _, e := range g.entries {
			if exists(g.typ, e.Name) {
				p.Imports = append(p.Imports, Object{{"to", g.typ + "." + e.Name}, {"id", e.Name}})
			}
		}
	}
}

// ImportAddresses lists the addresses ImportExisting added.
func (p *Project) ImportAddresses() []string {
	out := []string{}
	for _, e := range p.Imports {
		if o, ok := e.(Object); ok && len(o) > 0 {
			out = append(out, str(o[0].Val))
		}
	}
	return out
}
