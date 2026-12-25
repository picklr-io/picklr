// Package compose converts a Docker Compose file into a Picklr
// configuration for the Docker provider.
package compose

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Named is one entry of a docker block mapping: its key (the Docker name)
// and its body.
type Named struct {
	Name string
	Body Object
}

// Project is a converted Compose project.
type Project struct {
	Name       string
	Images     []Named
	Networks   []Named
	Volumes    []Named
	Containers []Named
	// Skipped are the services left out because none of their profiles is
	// active.
	Skipped []string
	// Imports are Config.pkl imports entries (see --import).
	Imports Listing
	// Warnings name the settings that weren't converted.
	Warnings []string

	networkNames map[string]string // compose key -> Docker name
	externalNets map[string]bool
	volumeNames  map[string]string
	externalVols map[string]bool
	containers   map[string]string   // service -> (first) container name
	replicas     map[string][]string // service -> every container name
	waitHealthy  map[string]bool     // services a dependent waits on (service_healthy)
	runsOnce     map[string]bool     // services a dependent waits to complete
	lookup       func(string) (string, bool)
	dir          string
	secrets      map[string]string // top-level secret -> file
	configs      map[string]string // top-level config -> file
	// inline holds top-level configs and secrets without a file: their
	// content (a string, or Raw Pkl reading an environment variable),
	// keyed "configs.<name>" or "secrets.<name>". Services get them as
	// container uploads.
	inline     map[string]any
	defaultNet bool
}

// Options control a conversion.
type Options struct {
	// Project is the project name; when empty, the file's `name`, else the
	// directory holding the file.
	Project string
	// Env holds the variables used for interpolation (on top of .env).
	Env map[string]string
	// Profiles are the active profiles; services with profiles are skipped
	// unless one of theirs is active ("*" activates all).
	Profiles []string
}

var projectNameRe = regexp.MustCompile(`[^a-z0-9_-]+`)

// LoadFile reads and converts a Compose file.
func LoadFile(path string, opts Options) (*Project, error) {
	return LoadFiles([]string{path}, opts)
}

// LoadFiles reads Compose files, merges them in order as Compose does (later
// files override earlier ones) and converts the result. The .env file and
// the default project name come from the first file's directory.
func LoadFiles(paths []string, opts Options) (*Project, error) {
	if len(paths) == 0 {
		return nil, fmt.Errorf("no compose file")
	}
	dotenv, err := LoadDotEnv(filepath.Join(filepath.Dir(paths[0]), ".env"))
	if err != nil {
		return nil, fmt.Errorf("reading .env: %w", err)
	}
	if opts.Project == "" {
		abs, _ := filepath.Abs(paths[0])
		opts.Project = filepath.Base(filepath.Dir(abs))
	}
	lookup := func(name string) (string, bool) {
		if v, ok := opts.Env[name]; ok {
			return v, true
		}
		v, ok := dotenv[name]
		return v, ok
	}
	missing := map[string]bool{}
	loader := &docLoader{lookup: lookup, missing: missing, cache: map[string]map[string]any{}}
	var docs []map[string]any
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		doc, err := parseDoc(data, lookup, missing)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		if err := loader.resolveExtends(doc, filepath.Dir(path)); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		docs = append(docs, doc)
	}
	return convertDoc(mergeDocs(docs), docSource{project: opts.Project, profiles: opts.Profiles, missing: missing, lookup: lookup, dir: filepath.Dir(paths[0])})
}

func parseDoc(data []byte, lookup func(string) (string, bool), missing map[string]bool) (map[string]any, error) {
	var doc map[string]any
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("parsing compose file: %w", err)
	}
	interpolateAll(doc, lookup, missing)
	return doc, nil
}

// Convert converts Compose YAML. defaultProject is used when the file has no
// `name`.
func Convert(data []byte, defaultProject string, lookup func(string) (string, bool)) (*Project, error) {
	missing := map[string]bool{}
	doc, err := parseDoc(data, lookup, missing)
	if err != nil {
		return nil, err
	}
	loader := &docLoader{lookup: lookup, missing: missing, cache: map[string]map[string]any{}}
	if err := loader.resolveExtends(doc, "."); err != nil {
		return nil, err
	}
	return convertDoc(doc, docSource{project: defaultProject, missing: missing, lookup: lookup, dir: "."})
}

// docSource describes where a merged document came from.
type docSource struct {
	project  string // default project name
	profiles []string
	missing  map[string]bool // variables interpolation didn't find
	lookup   func(string) (string, bool)
	dir      string // the project directory: env_file paths are relative to it
}

func convertDoc(doc map[string]any, src docSource) (*Project, error) {
	defaultProject, profiles, missing := src.project, src.profiles, src.missing
	name := str(doc["name"])
	if name == "" {
		name = defaultProject
	}
	name = projectNameRe.ReplaceAllString(strings.ToLower(name), "")
	p := &Project{
		Name:         name,
		networkNames: map[string]string{},
		externalNets: map[string]bool{},
		volumeNames:  map[string]string{},
		externalVols: map[string]bool{},
		containers:   map[string]string{},
		lookup:       src.lookup,
		dir:          src.dir,
		replicas:     map[string][]string{},
		waitHealthy:  map[string]bool{},
		runsOnce:     map[string]bool{},
		secrets:      map[string]string{},
		configs:      map[string]string{},
		inline:       map[string]any{},
	}
	for _, n := range sortedKeys(missing) {
		p.warn("variable %s is not set; it was replaced by an empty string", n)
	}
	for k := range doc {
		switch k {
		case "name", "services", "networks", "volumes", "version", "secrets", "configs":
		default:
			if strings.HasPrefix(k, "x-") {
				continue // extension fields, for YAML anchors
			}
			p.warn("top-level %s", k)
		}
	}

	services, _ := doc["services"].(map[string]any)
	if len(services) == 0 {
		return nil, fmt.Errorf("the compose file has no services")
	}
	services = p.activeServices(services, profiles)
	if len(services) == 0 {
		return nil, fmt.Errorf("no service is enabled by the active profiles (%s)", strings.Join(profiles, ", "))
	}
	for _, svc := range sortedKeys(services) {
		m, _ := services[svc].(map[string]any)
		names := p.replicaNames(svc, m)
		p.containers[svc] = names[0]
		p.replicas[svc] = names
	}
	p.dependencyConditions(services)
	p.convertSecrets(asMap(doc["secrets"]))
	p.convertConfigs(asMap(doc["configs"]))
	p.convertNetworks(asMap(doc["networks"]))
	p.convertVolumes(asMap(doc["volumes"]))
	for _, svc := range sortedKeys(services) {
		p.convertService(svc, asMap(services[svc]))
	}
	if p.defaultNet {
		p.Networks = append(p.Networks, Named{Name: name + "_default", Body: Object{}})
		sort.Slice(p.Networks, func(i, j int) bool { return p.Networks[i].Name < p.Networks[j].Name })
	}
	return p, nil
}

func (p *Project) warn(format string, args ...any) {
	p.Warnings = append(p.Warnings, fmt.Sprintf(format, args...))
}

func (p *Project) convertNetworks(nets map[string]any) {
	for _, key := range sortedKeys(nets) {
		m := asMap(nets[key])
		dname := str(m["name"])
		if isTrue(m["external"]) {
			if dname == "" {
				dname = key
			}
			p.networkNames[key] = dname
			p.externalNets[key] = true
			continue
		}
		if dname == "" {
			dname = p.Name + "_" + key
		}
		p.networkNames[key] = dname
		body := Object{}
		if d := str(m["driver"]); d != "" && d != "bridge" {
			body = append(body, Field{"driver", d})
		}
		if isTrue(m["internal"]) {
			body = append(body, Field{"internal", true})
		}
		if isTrue(m["attachable"]) {
			body = append(body, Field{"attachable", true})
		}
		if isTrue(m["enable_ipv6"]) {
			body = append(body, Field{"enableIpv6", true})
		}
		if l := stringMap(m["labels"]); len(l) > 0 {
			body = append(body, Field{"labels", l})
		}
		if o := stringMap(m["driver_opts"]); len(o) > 0 {
			body = append(body, Field{"options", o})
		}
		if ipam := asMap(m["ipam"]); ipam != nil {
			var ranges Listing
			for _, c := range asList(ipam["config"]) {
				cm := asMap(c)
				if str(cm["subnet"]) == "" {
					continue
				}
				r := Object{{"subnet", str(cm["subnet"])}}
				if g := str(cm["gateway"]); g != "" {
					r = append(r, Field{"gateway", g})
				}
				if ir := str(cm["ip_range"]); ir != "" {
					r = append(r, Field{"ipRange", ir})
				}
				ranges = append(ranges, r)
			}
			if len(ranges) > 0 {
				body = append(body, Field{"ipam", ranges})
			}
			for k := range ipam {
				if k != "config" {
					p.warn("networks.%s.ipam.%s", key, k)
				}
			}
		}
		for k := range m {
			switch k {
			case "name", "external", "driver", "internal", "attachable", "enable_ipv6", "labels", "driver_opts", "ipam":
			default:
				p.warn("networks.%s.%s", key, k)
			}
		}
		p.Networks = append(p.Networks, Named{dname, body})
	}
}

func (p *Project) convertVolumes(vols map[string]any) {
	for _, key := range sortedKeys(vols) {
		m := asMap(vols[key])
		dname := str(m["name"])
		if isTrue(m["external"]) {
			if dname == "" {
				dname = key
			}
			p.volumeNames[key] = dname
			p.externalVols[key] = true
			continue
		}
		if dname == "" {
			dname = p.Name + "_" + key
		}
		p.volumeNames[key] = dname
		body := Object{}
		if d := str(m["driver"]); d != "" && d != "local" {
			body = append(body, Field{"driver", d})
		}
		if o := stringMap(m["driver_opts"]); len(o) > 0 {
			body = append(body, Field{"driverOpts", o})
		}
		if l := stringMap(m["labels"]); len(l) > 0 {
			body = append(body, Field{"labels", l})
		}
		for k := range m {
			switch k {
			case "name", "external", "driver", "driver_opts", "labels":
			default:
				p.warn("volumes.%s.%s", key, k)
			}
		}
		p.Volumes = append(p.Volumes, Named{dname, body})
	}
}

// networkRef is how a container names a network: a ptr:// reference to a
// network the configuration creates, or the name of an external one.
func (p *Project) networkRef(key string) string {
	name, ok := p.networkNames[key]
	if !ok {
		name = key
	}
	if p.externalNets[key] {
		return name
	}
	return "ptr://docker_network/" + name + "/name"
}

func (p *Project) convertService(svc string, m map[string]any) {
	body := Object{}
	handled := map[string]bool{"container_name": true}
	set := func(key string, v any) { body = append(body, Field{key, v}) }
	use := func(keys ...string) {
		for _, k := range keys {
			handled[k] = true
		}
	}

	use("image", "build", "profiles", "scale")
	image := str(m["image"])
	built := false
	if m["build"] != nil {
		image, built = p.convertBuild(svc, image, m["build"])
	}
	if image == "" {
		p.warn("services.%s has neither image nor build; it was skipped", svc)
		return
	}
	set("image", image)

	use("pull_policy")
	switch pp := str(m["pull_policy"]); {
	case pp == "" || pp == "missing" || pp == "if_not_present":
	case built:
		// The image is built by its docker_image, so there is nothing to
		// pull.
	case pp == "always" || pp == "never":
		set("pullPolicy", pp)
	default:
		p.warn("services.%s.pull_policy %q", svc, pp)
	}

	use("command", "entrypoint")
	if c := commandList(m["command"]); c != nil {
		set("command", c)
	}
	if e := commandList(m["entrypoint"]); e != nil {
		set("entrypoint", e)
	}

	use("environment", "env_file")
	env := p.serviceEnv(svc, m)
	if len(env) > 0 {
		set("env", env)
	}

	use("ports", "expose")
	if pub := p.convertPorts(svc, m["ports"]); len(pub) > 0 {
		set("publish", pub)
	}

	use("volumes", "configs")
	mounts := append(p.convertMounts(svc, m["volumes"]), p.serviceConfigs(svc, m["configs"])...)
	if len(mounts) > 0 {
		set("mounts", mounts)
	}

	if up, secret := p.serviceUploads(svc, m); len(up) > 0 {
		set("uploads", up)
		if secret {
			// Masked in plans and state output.
			set("sensitiveProperties", Listing{"uploads"})
		}
	}

	use("volumes_from")
	from, fromDeps := p.volumesFrom(svc, m["volumes_from"])
	if len(from) > 0 {
		set("volumesFrom", from)
	}

	use("links", "external_links")
	links, linkDeps := p.links(svc, m["links"], m["external_links"])
	if len(links) > 0 {
		set("links", links)
	}
	fromDeps = append(fromDeps, linkDeps...)

	use("networks", "network_mode")
	if mode := str(m["network_mode"]); mode != "" {
		if strings.HasPrefix(mode, "service:") {
			mode = "container:" + p.containers[strings.TrimPrefix(mode, "service:")]
		}
		set("networkMode", mode)
	} else {
		nets, aliases, ipv4 := p.serviceNetworks(svc, m["networks"])
		set("networks", nets)
		if len(aliases) > 0 {
			set("networkAliases", aliases)
		}
		if ipv4 != "" {
			set("ipv4Address", ipv4)
		}
	}

	use("restart")
	r := str(m["restart"])
	if r == "" {
		r = p.restartPolicy(svc, asMap(asMap(m["deploy"])["restart_policy"]))
	}
	if r != "" && r != "no" {
		if base, _, ok := strings.Cut(r, ":"); ok {
			p.warn("services.%s.restart retry count (%s)", svc, r)
			r = base
		}
		set("restart", r)
	}

	use("labels", "label_file")
	if l := p.serviceLabels(svc, m); len(l) > 0 {
		set("labels", l)
	}

	use("depends_on")
	var deps Listing
	if built {
		deps = append(deps, "docker_image."+image)
	}
	for _, d := range dependsOn(m["depends_on"]) {
		for _, c := range p.replicas[d] {
			deps = append(deps, "docker_container."+c)
		}
	}
	// A container sharing another service's network, PID or IPC namespace
	// needs that container to exist first, as Compose orders it.
	// Mounting a service's volumes (volumes_from) needs its container too.
	for _, key := range []string{"network_mode", "pid", "ipc"} {
		if dep, ok := strings.CutPrefix(str(m[key]), "service:"); ok && p.containers[dep] != "" {
			fromDeps = append(fromDeps, p.containers[dep])
		}
	}
	for _, c := range fromDeps {
		if d := "docker_container." + c; !slices.Contains(deps, any(d)) {
			deps = append(deps, d)
		}
	}
	if len(deps) > 0 {
		set("dependsOn", deps)
	}
	if p.waitHealthy[svc] {
		set("wait", true)
	}
	if p.runsOnce[svc] {
		set("mustRun", false)
	}

	body = append(body, p.convertSettings(svc, m, use)...)

	for _, k := range sortedKeys(m) {
		if !handled[k] && !strings.HasPrefix(k, "x-") {
			p.warn("services.%s.%s", svc, k)
		}
	}
	for _, name := range p.replicas[svc] {
		p.Containers = append(p.Containers, Named{name, body})
	}
	if n := len(p.replicas[svc]); n > 1 {
		for _, f := range body {
			if f.Key == "ipv4Address" || f.Key == "macAddress" {
				p.warn("services.%s.%s is the same on all %d replicas, which Docker refuses", svc, f.Key, n)
			}
		}
		if hostPorts(body) {
			p.warn("services.%s publishes fixed host ports on all %d replicas; only one can bind them", svc, n)
		}
	}
}

func (p *Project) serviceNetworks(svc string, v any) (nets Listing, aliases Listing, ipv4 string) {
	var keys []string
	cfg := map[string]map[string]any{}
	switch t := v.(type) {
	case nil:
		p.defaultNet = true
		return Listing{"ptr://docker_network/" + p.Name + "_default/name"}, nil, ""
	case []any:
		for _, e := range t {
			keys = append(keys, str(e))
		}
	case map[string]any:
		keys = sortedKeys(t)
		for k, e := range t {
			cfg[k] = asMap(e)
		}
	}
	seen := map[string]bool{}
	for i, k := range keys {
		if k == "default" {
			if _, declared := p.networkNames["default"]; !declared {
				p.defaultNet = true
				nets = append(nets, "ptr://docker_network/"+p.Name+"_default/name")
				continue
			}
		}
		nets = append(nets, p.networkRef(k))
		c := cfg[k]
		for _, a := range asStrings(c["aliases"]) {
			if !seen[a] {
				seen[a] = true
				aliases = append(aliases, a)
			}
		}
		if a := str(c["ipv4_address"]); a != "" {
			if i == 0 {
				ipv4 = a
			} else {
				p.warn("services.%s.networks.%s.ipv4_address (only the first network's address is kept)", svc, k)
			}
		}
		for ck := range c {
			if ck != "aliases" && ck != "ipv4_address" {
				p.warn("services.%s.networks.%s.%s", svc, k, ck)
			}
		}
	}
	return nets, aliases, ipv4
}

// dependencyConditions records the services that a dependent waits on:
// with service_healthy, the service's containers get wait = true, so apply
// creates dependents only once they are healthy; with
// service_completed_successfully, they get mustRun = false, since they are
// meant to exit, but Picklr doesn't wait for them to finish, which it says.
func (p *Project) dependencyConditions(services map[string]any) {
	for _, svc := range sortedKeys(services) {
		deps, _ := asMap(services[svc])["depends_on"].(map[string]any)
		for _, dep := range sortedKeys(deps) {
			if _, ok := services[dep]; !ok {
				continue
			}
			switch str(asMap(deps[dep])["condition"]) {
			case "service_healthy":
				p.waitHealthy[dep] = true
			case "service_completed_successfully":
				p.runsOnce[dep] = true
				p.warn("services.%s waits for %s to complete; Picklr creates %s first but doesn't wait for it to exit", svc, dep, dep)
			}
		}
	}
}

// restartPolicy converts deploy.restart_policy, which Compose applies when
// restart is unset: condition any (the default) is "always", on-failure is
// "on-failure" and none is "no". Its retry settings have no equivalent.
func (p *Project) restartPolicy(svc string, m map[string]any) string {
	if m == nil {
		return ""
	}
	for _, k := range sortedKeys(m) {
		if k != "condition" {
			p.warn("services.%s.deploy.restart_policy.%s", svc, k)
		}
	}
	switch c := str(m["condition"]); c {
	case "", "any":
		return "always"
	case "on-failure":
		return "on-failure"
	case "none":
		return "no"
	default:
		p.warn("services.%s.deploy.restart_policy.condition %q", svc, c)
		return ""
	}
}

func dependsOn(v any) []string {
	switch t := v.(type) {
	case []any:
		var out []string
		for _, e := range t {
			out = append(out, str(e))
		}
		sort.Strings(out)
		return out
	case map[string]any:
		return sortedKeys(t)
	}
	return nil
}

var portRe = regexp.MustCompile(`^(?:(?:\[([0-9a-fA-F:.]+)\]|([0-9]+\.[0-9.]+)):)?(?:([0-9]+(?:-[0-9]+)?)?:)?([0-9]+(?:-[0-9]+)?)(?:/(tcp|udp|sctp))?$`)

func (p *Project) convertPorts(svc string, v any) Listing {
	var out Listing
	for _, e := range asList(v) {
		if m, ok := e.(map[string]any); ok {
			target, _ := strconv.Atoi(str(m["target"]))
			if target == 0 {
				p.warn("services.%s.ports entry without a target", svc)
				continue
			}
			pub := Object{{"containerPort", target}}
			if hp := str(m["published"]); hp != "" {
				if n, err := strconv.Atoi(hp); err == nil {
					pub = append(pub, Field{"hostPort", n})
				} else {
					p.warn("services.%s.ports published range %s", svc, hp)
				}
			}
			if proto := str(m["protocol"]); proto != "" && proto != "tcp" {
				pub = append(pub, Field{"protocol", proto})
			}
			if ip := str(m["host_ip"]); ip != "" {
				pub = append(pub, Field{"hostIp", ip})
			}
			out = append(out, pub)
			continue
		}
		spec := str(e)
		mm := portRe.FindStringSubmatch(spec)
		if mm == nil {
			p.warn("services.%s.ports %q", svc, spec)
			continue
		}
		ip := mm[1] + mm[2]
		hostLo, hostHi := portRange(mm[3])
		ctrLo, ctrHi := portRange(mm[4])
		if mm[3] != "" && hostHi-hostLo != ctrHi-ctrLo {
			p.warn("services.%s.ports %q: host and container ranges differ", svc, spec)
			continue
		}
		for i := 0; i <= ctrHi-ctrLo; i++ {
			pub := Object{{"containerPort", ctrLo + i}}
			if mm[3] != "" {
				pub = append(pub, Field{"hostPort", hostLo + i})
			}
			if mm[5] != "" && mm[5] != "tcp" {
				pub = append(pub, Field{"protocol", mm[5]})
			}
			if ip != "" {
				pub = append(pub, Field{"hostIp", ip})
			}
			out = append(out, pub)
		}
	}
	return out
}

func portRange(s string) (lo, hi int) {
	if s == "" {
		return 0, 0
	}
	a, b, ok := strings.Cut(s, "-")
	lo, _ = strconv.Atoi(a)
	hi = lo
	if ok {
		hi, _ = strconv.Atoi(b)
	}
	return lo, hi
}

func (p *Project) convertMounts(svc string, v any) Listing {
	var out Listing
	for _, e := range asList(v) {
		var typ, source, target string
		var readOnly bool
		var tmpfsSize any
		if m, ok := e.(map[string]any); ok {
			typ, source, target = str(m["type"]), str(m["source"]), str(m["target"])
			readOnly = isTrue(m["read_only"])
			if t := asMap(m["tmpfs"]); t != nil {
				tmpfsSize = t["size"]
			}
		} else {
			parts := strings.Split(str(e), ":")
			switch len(parts) {
			case 1:
				target = parts[0]
			case 2:
				source, target = parts[0], parts[1]
			default:
				source, target = parts[0], parts[1]
				for _, o := range strings.Split(parts[2], ",") {
					switch o {
					case "ro":
						readOnly = true
					case "rw", "z", "Z":
					default:
						p.warn("services.%s.volumes option %q on %s", svc, o, target)
					}
				}
			}
			switch {
			case source == "":
				typ = "volume"
			case strings.HasPrefix(source, ".") || strings.HasPrefix(source, "/") || strings.HasPrefix(source, "~"):
				typ = "bind"
			default:
				typ = "volume"
			}
		}
		if typ == "volume" && source == "" {
			source = p.anonymousVolume(svc, target)
		}
		mount := Object{{"type", typ}}
		switch typ {
		case "volume":
			name, declared := p.volumeNames[source]
			if !declared {
				p.warn("services.%s.volumes %s is not declared under volumes; it is used by name", svc, source)
				mount = append(mount, Field{"source", source})
			} else if p.externalVols[source] {
				mount = append(mount, Field{"source", name})
			} else {
				mount = append(mount, Field{"source", "ptr://docker_volume/" + name + "/name"})
			}
		case "bind":
			if strings.HasPrefix(source, "~") {
				if home, err := os.UserHomeDir(); err == nil {
					source = home + source[1:]
				}
			}
			mount = append(mount, Field{"source", source})
		case "tmpfs":
		default:
			p.warn("services.%s.volumes type %s at %s", svc, typ, target)
			continue
		}
		mount = append(mount, Field{"target", target})
		if readOnly {
			mount = append(mount, Field{"readOnly", true})
		}
		if tmpfsSize != nil {
			if size, ok := dataSize(tmpfsSize); ok {
				mount = append(mount, Field{"tmpfsSize", size})
			}
		}
		out = append(out, mount)
	}
	return out
}

// commandList returns a command as a listing: a list as is, a string split
// like a shell would.
func commandList(v any) Listing {
	switch t := v.(type) {
	case nil:
		return nil
	case []any:
		out := Listing{}
		for _, e := range t {
			out = append(out, str(e))
		}
		return out
	default:
		out := Listing{}
		for _, w := range shellSplit(str(t)) {
			out = append(out, w)
		}
		return out
	}
}

// shellSplit splits a command line into words, honouring single and double
// quotes and backslash escapes.
func shellSplit(s string) []string {
	var words []string
	var cur strings.Builder
	inWord := false
	var quote rune
	escaped := false
	for _, r := range s {
		switch {
		case escaped:
			cur.WriteRune(r)
			escaped = false
		case r == '\\' && quote != '\'':
			escaped = true
			inWord = true
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '\'' || r == '"':
			quote = r
			inWord = true
		case r == ' ' || r == '\t' || r == '\n':
			if inWord {
				words = append(words, cur.String())
				cur.Reset()
				inWord = false
			}
		default:
			cur.WriteRune(r)
			inWord = true
		}
	}
	if inWord {
		words = append(words, cur.String())
	}
	return words
}

var sizeRe = regexp.MustCompile(`^([0-9]+(?:\.[0-9]+)?)\s*([a-zA-Z]*)$`)

// dataSize converts a Compose size ("128m", "1g", "512k", "1024", 1024) into
// a Pkl DataSize.
func dataSize(v any) (Raw, bool) {
	switch t := v.(type) {
	case int:
		return Raw(fmt.Sprintf("%d.b", t)), true
	case float64:
		return Raw(fmt.Sprintf("%d.b", int64(t))), true
	}
	m := sizeRe.FindStringSubmatch(strings.TrimSpace(str(v)))
	if m == nil {
		return "", false
	}
	unit := map[string]string{"": "b", "b": "b", "k": "kib", "kb": "kib", "m": "mib", "mb": "mib", "g": "gib", "gb": "gib"}[strings.ToLower(m[2])]
	if unit == "" {
		return "", false
	}
	return Raw(m[1] + "." + unit), true
}

// Helpers for decoded YAML.

func str(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case bool:
		return strconv.FormatBool(t)
	case int:
		return strconv.Itoa(t)
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	}
	return fmt.Sprint(v)
}

func isTrue(v any) bool {
	switch t := v.(type) {
	case bool:
		return t
	case string:
		return t == "true" || t == "yes"
	}
	return false
}

func asMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func asList(v any) []any {
	l, _ := v.([]any)
	return l
}

func asStrings(v any) []string {
	switch t := v.(type) {
	case string:
		return []string{t}
	case []any:
		var out []string
		for _, e := range t {
			out = append(out, str(e))
		}
		return out
	}
	return nil
}

// stringMap reads a map or a list of KEY=VALUE strings (Compose's two forms
// for environment, labels and similar); a list entry without "=" or a null
// map value takes the variable from the environment Compose would use, which
// isn't available here, so it becomes "".
func stringMap(v any) Mapping {
	out := Mapping{}
	switch t := v.(type) {
	case map[string]any:
		for k, e := range t {
			out[k] = str(e)
		}
	case []any:
		for _, e := range t {
			k, val, _ := strings.Cut(str(e), "=")
			out[k] = val
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
