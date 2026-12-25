package compose

import "slices"

// activeServices returns the services docker compose up would start with the
// profiles active: those without profiles, and those with an active one.
// Skipped services are recorded, and a dependency on one is reported.
func (p *Project) activeServices(services map[string]any, profiles []string) map[string]any {
	active := map[string]any{}
	for _, name := range sortedKeys(services) {
		svc := asMap(services[name])
		want := asStrings(svc["profiles"])
		if len(want) == 0 || slices.Contains(profiles, "*") || slices.ContainsFunc(want, func(w string) bool { return slices.Contains(profiles, w) }) {
			active[name] = services[name]
			continue
		}
		p.Skipped = append(p.Skipped, name)
	}
	for _, name := range sortedKeys(active) {
		deps := asMap(active[name])["depends_on"]
		for _, dep := range dependsOn(deps) {
			if m, ok := deps.(map[string]any); ok && asMap(m[dep])["required"] == false {
				continue // an optional dependency (required: false)
			}
			if _, ok := active[dep]; !ok && slices.Contains(p.Skipped, dep) {
				p.warn("services.%s depends on %s, which no active profile enables", name, dep)
			}
		}
	}
	return active
}
