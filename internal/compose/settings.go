package compose

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// convertSecrets records the files of the top-level secrets, which services
// refer to by name, and environment secrets (see p.inline).
func (p *Project) convertSecrets(secrets map[string]any) {
	for _, key := range sortedKeys(secrets) {
		m := asMap(secrets[key])
		if f := str(m["file"]); f != "" {
			p.secrets[key] = f
			continue
		}
		if env := str(m["environment"]); env != "" {
			p.inline["secrets."+key] = envRead(env)
			continue
		}
		p.warn("secrets.%s (only file and environment secrets are converted)", key)
	}
}

// convertConfigs records the files of the top-level configs, and the
// content of inline and environment configs (see p.inline).
func (p *Project) convertConfigs(configs map[string]any) {
	for _, key := range sortedKeys(configs) {
		m := asMap(configs[key])
		if f := str(m["file"]); f != "" {
			p.configs[key] = f
			continue
		}
		if env := str(m["environment"]); env != "" {
			p.inline["configs."+key] = envRead(env)
			continue
		}
		if c, ok := m["content"]; ok {
			p.inline["configs."+key] = str(c)
			continue
		}
		p.warn("configs.%s (only file, environment and content configs are converted)", key)
	}
}

// serviceConfigs mounts a service's configs read-only, as Compose does: at
// /<name> unless a target is given.
func (p *Project) serviceConfigs(svc string, v any) Listing {
	var out Listing
	for _, e := range asList(v) {
		source, target := str(e), ""
		if m := asMap(e); m != nil {
			source, target = str(m["source"]), str(m["target"])
			for _, k := range sortedKeys(m) {
				if k != "source" && k != "target" && p.inline["configs."+source] == nil {
					p.warn("services.%s.configs.%s.%s", svc, source, k)
				}
			}
		}
		if _, ok := p.inline["configs."+source]; ok {
			continue // an upload: serviceUploads
		}
		file, ok := p.configs[source]
		if !ok {
			p.warn("services.%s.configs %s (not a file config)", svc, source)
			continue
		}
		if target == "" {
			target = "/" + source
		}
		out = append(out, Object{{"type", "bind"}, {"source", file}, {"target", target}, {"readOnly", true}})
	}
	return out
}

// convertSettings converts the container settings that map one to one onto
// Docker provider fields. Keys it marks with use are not reported as
// unconverted.
func (p *Project) convertSettings(svc string, m map[string]any, use func(...string)) Object {
	var body Object
	set := func(key string, v any) { body = append(body, Field{key, v}) }
	warn := func(format string, args ...any) {
		p.warn("services.%s."+format, append([]any{svc}, args...)...)
	}

	for _, kv := range [][2]string{
		{"hostname", "hostname"}, {"working_dir", "workingDir"}, {"user", "user"},
		{"stop_signal", "stopSignal"}, {"mac_address", "macAddress"}, {"cpuset", "cpusetCpus"},
		{"pid", "pidMode"}, {"ipc", "ipcMode"}, {"userns_mode", "usernsMode"},
		{"cgroup_parent", "cgroupParent"}, {"runtime", "runtime"}, {"uts", "utsMode"},
		{"cgroup", "cgroupnsMode"},
		{"platform", "platform"}, {"domainname", "domainname"},
	} {
		use(kv[0])
		if v := str(m[kv[0]]); v != "" {
			if kv[0] == "mac_address" && str(m["network_mode"]) != "" {
				warn("mac_address with network_mode")
				continue
			}
			if kv[0] == "pid" || kv[0] == "ipc" {
				// Like network_mode, "service:<name>" shares that
				// service's (first) container's namespace.
				if dep, ok := strings.CutPrefix(v, "service:"); ok {
					v = "container:" + p.containers[dep]
				}
			}
			set(kv[1], v)
		}
	}
	for _, kv := range [][2]string{
		{"init", "init"}, {"privileged", "privileged"}, {"read_only", "readOnly"},
		{"tty", "tty"}, {"stdin_open", "stdinOpen"}, {"oom_kill_disable", "oomKillDisable"},
	} {
		use(kv[0])
		if isTrue(m[kv[0]]) {
			set(kv[1], true)
		}
	}
	for _, kv := range [][2]string{
		{"dns", "dns"}, {"dns_search", "dnsSearch"}, {"dns_opt", "dnsOptions"}, {"device_cgroup_rules", "deviceCgroupRules"}, {"cap_add", "capAdd"},
		{"cap_drop", "capDrop"}, {"security_opt", "securityOpt"}, {"group_add", "groupAdd"},
	} {
		use(kv[0])
		if l := asStrings(m[kv[0]]); len(l) > 0 {
			set(kv[1], toListing(l))
		}
	}

	use("stop_grace_period")
	if v := m["stop_grace_period"]; v != nil {
		if d, ok := duration(v); ok {
			set("stopTimeout", d)
		} else {
			warn("stop_grace_period %q", str(v))
		}
	}

	use("extra_hosts")
	if hosts := extraHosts(m["extra_hosts"]); len(hosts) > 0 {
		set("extraHosts", hosts)
	}

	use("annotations")
	if a := keyValues(m["annotations"]); len(a) > 0 {
		set("annotations", a)
	}

	for _, kv := range [][2]string{{"post_start", "postStart"}, {"pre_stop", "preStop"}} {
		use(kv[0])
		if h := p.hooks(svc, kv[0], m[kv[0]]); len(h) > 0 {
			set(kv[1], h)
		}
	}

	use("tmpfs")
	if t := tmpfs(m["tmpfs"]); len(t) > 0 {
		set("tmpfs", t)
	}

	use("sysctls")
	if s := keyValues(m["sysctls"]); len(s) > 0 {
		set("sysctls", s)
	}

	use("ulimits")
	if u := p.ulimits(svc, asMap(m["ulimits"])); len(u) > 0 {
		set("ulimits", u)
	}

	use("devices")
	if d := p.devices(svc, m["devices"]); len(d) > 0 {
		set("devices", d)
	}

	use("shm_size")
	if v := m["shm_size"]; v != nil {
		if size, ok := dataSize(v); ok {
			set("shmSize", size)
		} else {
			warn("shm_size %q", str(v))
		}
	}

	use("healthcheck")
	if hc := p.healthcheck(svc, asMap(m["healthcheck"])); hc != nil {
		set("healthcheck", hc)
	}

	use("logging")
	if lg := asMap(m["logging"]); lg != nil {
		obj := Object{}
		if d := str(lg["driver"]); d != "" {
			obj = append(obj, Field{"driver", d})
		}
		if o := stringMap(lg["options"]); len(o) > 0 {
			obj = append(obj, Field{"options", o})
		}
		set("logging", obj)
	}

	use("secrets")
	if s := p.serviceSecrets(svc, m["secrets"]); len(s) > 0 {
		set("secrets", s)
	}

	// Resource limits: the service keys, or deploy.resources as Compose
	// applies them outside Swarm.
	use("mem_limit", "gpus", "memswap_limit", "mem_reservation", "cpus", "cpu_shares", "pids_limit", "deploy",
		"cpu_period", "cpu_quota", "blkio_config")
	limits, reservations := map[string]any{}, map[string]any{}
	if deploy := asMap(m["deploy"]); deploy != nil {
		res := asMap(deploy["resources"])
		limits, reservations = asMapOr(res["limits"]), asMapOr(res["reservations"])
		for _, k := range sortedKeys(deploy) {
			if k != "resources" && k != "replicas" && k != "restart_policy" {
				warn("deploy.%s", k)
			}
		}
		for _, k := range sortedKeys(res) {
			if k != "limits" && k != "reservations" {
				warn("deploy.resources.%s", k)
			}
		}
		for _, k := range sortedKeys(limits) {
			if k != "memory" && k != "cpus" && k != "pids" {
				warn("deploy.resources.limits.%s", k)
			}
		}
		for _, k := range sortedKeys(reservations) {
			if k != "memory" && k != "devices" {
				warn("deploy.resources.reservations.%s", k)
			}
		}
	}
	if g := p.gpus(svc, m["gpus"], reservations["devices"]); len(g) > 0 {
		set("gpus", g)
	}

	first := func(vs ...any) any {
		for _, v := range vs {
			if v != nil {
				return v
			}
		}
		return nil
	}
	if v := first(m["mem_limit"], limits["memory"]); v != nil {
		if size, ok := dataSize(v); ok {
			set("memory", size)
		} else {
			warn("mem_limit %q", str(v))
		}
	}
	if v := first(m["mem_reservation"], reservations["memory"]); v != nil {
		if size, ok := dataSize(v); ok {
			set("memoryReservation", size)
		} else {
			warn("mem_reservation %q", str(v))
		}
	}
	if v := m["memswap_limit"]; v != nil {
		if s := str(v); s == "-1" {
			set("memorySwap", "unlimited")
		} else if size, ok := dataSize(v); ok {
			set("memorySwap", size)
		} else {
			warn("memswap_limit %q", s)
		}
	}
	if v := first(m["cpus"], limits["cpus"]); v != nil {
		if n, err := strconv.ParseFloat(str(v), 64); err == nil && n > 0 {
			set("cpus", Raw(strconv.FormatFloat(n, 'f', -1, 64)))
		} else {
			warn("cpus %q", str(v))
		}
	}
	if v := m["cpu_shares"]; v != nil {
		if n, err := strconv.Atoi(str(v)); err == nil && n >= 2 {
			set("cpuShares", n)
		} else {
			warn("cpu_shares %q", str(v))
		}
	}
	use("oom_score_adj", "mem_swappiness")
	for _, kv := range [][4]any{{"oom_score_adj", "oomScoreAdj", -1000, 1000}, {"mem_swappiness", "memorySwappiness", 0, 100}} {
		key := kv[0].(string)
		if v := m[key]; v != nil {
			if n, err := strconv.Atoi(str(v)); err == nil && n >= kv[2].(int) && n <= kv[3].(int) {
				set(kv[1].(string), n)
			} else {
				warn("%s %q", key, str(v))
			}
		}
	}
	for _, kv := range [][2]string{{"cpu_period", "cpuPeriod"}, {"cpu_quota", "cpuQuota"}} {
		if v := m[kv[0]]; v != nil {
			if n, err := strconv.Atoi(str(v)); err == nil && n >= 1000 {
				set(kv[1], n)
			} else {
				warn("%s %q", kv[0], str(v))
			}
		}
	}
	if blkio := asMap(m["blkio_config"]); blkio != nil {
		devices := map[string]string{
			"weight_device": "blkioWeightDevice", "device_read_bps": "blkioDeviceReadBps",
			"device_write_bps": "blkioDeviceWriteBps", "device_read_iops": "blkioDeviceReadIops",
			"device_write_iops": "blkioDeviceWriteIops",
		}
		for _, k := range sortedKeys(blkio) {
			if field, ok := devices[k]; ok {
				if limits := blkioDeviceLimits(k, blkio[k], warn); len(limits) > 0 {
					set(field, limits)
				}
				continue
			}
			if k != "weight" {
				warn("blkio_config.%s", k)
				continue
			}
			if n, err := strconv.Atoi(str(blkio[k])); err == nil && n >= 10 && n <= 1000 {
				set("blkioWeight", n)
			} else {
				warn("blkio_config.weight %q", str(blkio[k]))
			}
		}
	}
	if v := first(m["pids_limit"], limits["pids"]); v != nil {
		if n, err := strconv.Atoi(str(v)); err == nil && n > 0 {
			set("pidsLimit", n)
		} else if str(v) != "-1" && str(v) != "0" {
			warn("pids_limit %q", str(v))
		}
	}
	return body
}

// duration converts a Compose duration ("10s", "1m30s", "1.5s") into a Pkl
// Duration in seconds.
func duration(v any) (Raw, bool) {
	d, err := time.ParseDuration(str(v))
	if err != nil || d < 0 {
		return "", false
	}
	return Raw(strconv.FormatFloat(d.Seconds(), 'f', -1, 64) + ".s"), true
}

// extraHosts reads a list of "host:ip" / "host=ip" entries or a map. An IPv6
// address keeps its colons: the host is everything before the first one.
func extraHosts(v any) Mapping {
	out := Mapping{}
	if m := asMap(v); m != nil {
		for k, ip := range m {
			out[k] = strings.Trim(str(ip), "[]")
		}
		return out
	}
	for _, e := range asStrings(v) {
		host, ip, ok := strings.Cut(e, "=")
		if !ok {
			host, ip, _ = strings.Cut(e, ":")
		}
		out[host] = strings.Trim(ip, "[]")
	}
	return out
}

// keyValues reads a map or a list of "k=v" entries.
func keyValues(v any) Mapping {
	if asMap(v) != nil {
		return stringMap(v)
	}
	out := Mapping{}
	for _, e := range asStrings(v) {
		k, val, _ := strings.Cut(e, "=")
		out[k] = val
	}
	return out
}

func (p *Project) ulimits(svc string, m map[string]any) Mapping {
	out := Mapping{}
	for _, name := range sortedKeys(m) {
		var soft, hard int
		var err1, err2 error
		if lim := asMap(m[name]); lim != nil {
			soft, err1 = strconv.Atoi(str(lim["soft"]))
			hard, err2 = strconv.Atoi(str(lim["hard"]))
		} else {
			soft, err1 = strconv.Atoi(str(m[name]))
			hard = soft
		}
		if err1 != nil || err2 != nil || hard < soft {
			p.warn("services.%s.ulimits.%s", svc, name)
			continue
		}
		obj := Object{{"soft", soft}}
		if hard != soft {
			obj = append(obj, Field{"hard", hard})
		}
		out[name] = obj
	}
	return out
}

func (p *Project) devices(svc string, v any) Listing {
	var out Listing
	for _, e := range asList(v) {
		var host, container, perms string
		if m := asMap(e); m != nil {
			host, container, perms = str(m["source"]), str(m["target"]), str(m["permissions"])
		} else {
			parts := strings.Split(str(e), ":")
			host = parts[0]
			if len(parts) > 1 {
				container = parts[1]
			}
			if len(parts) > 2 {
				perms = parts[2]
			}
		}
		if !strings.HasPrefix(host, "/dev/") {
			p.warn("services.%s.devices %q", svc, host)
			continue
		}
		obj := Object{{"hostPath", host}}
		if container != "" && container != host {
			obj = append(obj, Field{"containerPath", container})
		}
		if perms != "" && perms != "rwm" {
			obj = append(obj, Field{"permissions", perms})
		}
		out = append(out, obj)
	}
	return out
}

func (p *Project) healthcheck(svc string, m map[string]any) Object {
	if m == nil {
		return nil
	}
	if isTrue(m["disable"]) {
		return Object{{"disable", true}}
	}
	var test Listing
	switch t := m["test"].(type) {
	case string:
		test = Listing{"CMD-SHELL", t}
	case []any:
		test = toListing(asStrings(t))
	}
	if len(test) == 0 {
		p.warn("services.%s.healthcheck without test", svc)
		return nil
	}
	if test[0] == "NONE" {
		return Object{{"disable", true}}
	}
	obj := Object{{"test", test}}
	for _, kv := range [][2]string{
		{"interval", "interval"}, {"timeout", "timeout"},
		{"start_period", "startPeriod"}, {"start_interval", "startInterval"},
	} {
		if v := str(m[kv[0]]); v != "" {
			if _, err := time.ParseDuration(v); err != nil {
				p.warn("services.%s.healthcheck.%s %q", svc, kv[0], v)
				continue
			}
			obj = append(obj, Field{kv[1], v})
		}
	}
	if r := m["retries"]; r != nil {
		if n, err := strconv.Atoi(str(r)); err == nil {
			obj = append(obj, Field{"retries", n})
		}
	}
	for _, k := range sortedKeys(m) {
		switch k {
		case "test", "interval", "timeout", "start_period", "start_interval", "retries", "disable":
		default:
			p.warn("services.%s.healthcheck.%s", svc, k)
		}
	}
	return obj
}

func (p *Project) serviceSecrets(svc string, v any) Listing {
	var out Listing
	for _, e := range asList(v) {
		source, target := str(e), ""
		if m := asMap(e); m != nil {
			source, target = str(m["source"]), str(m["target"])
			for _, k := range sortedKeys(m) {
				if k != "source" && k != "target" && p.inline["secrets."+source] == nil {
					p.warn("services.%s.secrets.%s.%s", svc, source, k)
				}
			}
		}
		if _, ok := p.inline["secrets."+source]; ok {
			continue // an upload: serviceUploads
		}
		file, ok := p.secrets[source]
		if !ok {
			p.warn("services.%s.secrets %s (not a file secret)", svc, source)
			continue
		}
		if target == "" {
			target = source
		}
		if !strings.HasPrefix(target, "/") {
			target = "/run/secrets/" + target
		}
		out = append(out, Object{{"source", source}, {"target", target}, {"file", file}})
	}
	return out
}

func toListing(l []string) Listing {
	out := make(Listing, len(l))
	for i, s := range l {
		out[i] = s
	}
	return out
}

func asMapOr(v any) map[string]any {
	if m := asMap(v); m != nil {
		return m
	}
	return map[string]any{}
}

// volumesFrom converts volumes_from entries: a service name becomes the
// name of that service's (first) container, which the container then
// depends on (returned in deps), and "container:<name>" stays the name.
// Either may end in ":ro" or ":rw".
func (p *Project) volumesFrom(svc string, v any) (from Listing, deps []string) {
	for _, e := range asStrings(v) {
		src, mode := e, ""
		if i := strings.LastIndex(e, ":"); i >= 0 && (e[i+1:] == "ro" || e[i+1:] == "rw") {
			src, mode = e[:i], e[i:]
		}
		if name, ok := strings.CutPrefix(src, "container:"); ok {
			from = append(from, name+mode)
			continue
		}
		c := p.containers[src]
		if c == "" {
			p.warn("services.%s.volumes_from %s is not a service in the project", svc, src)
			continue
		}
		from = append(from, c+mode)
		deps = append(deps, c)
	}
	return from, deps
}

// tmpfs reads Compose tmpfs entries ("path" or "path:options", a string or
// a list) as path to options.
func tmpfs(v any) Mapping {
	out := Mapping{}
	for _, e := range asStrings(v) {
		path, opts, _ := strings.Cut(e, ":")
		out[path] = opts
	}
	return out
}

// links converts links ("service" or "service:alias") to alias to the
// service's (first) container, which the container then depends on, and
// external_links ("container" or "container:alias") to alias to that
// container.
func (p *Project) links(svc string, links, external any) (out Mapping, deps []string) {
	out = Mapping{}
	for _, e := range asStrings(links) {
		src, alias, ok := strings.Cut(e, ":")
		if !ok {
			alias = src
		}
		c := p.containers[src]
		if c == "" {
			p.warn("services.%s.links %s is not a service in the project", svc, src)
			continue
		}
		out[alias] = c
		deps = append(deps, c)
	}
	for _, e := range asStrings(external) {
		name, alias, ok := strings.Cut(e, ":")
		if !ok {
			alias = name
		}
		out[alias] = name
	}
	return out, deps
}

// hooks converts post_start or pre_stop entries to Hook objects.
func (p *Project) hooks(svc, key string, v any) Listing {
	var out Listing
	list, _ := v.([]any)
	for i, e := range list {
		m := asMap(e)
		cmd := commandList(m["command"])
		if len(cmd) == 0 {
			p.warn("services.%s.%s[%d] without command", svc, key, i)
			continue
		}
		h := Object{{"command", cmd}}
		if u := str(m["user"]); u != "" {
			h = append(h, Field{"user", u})
		}
		if d := str(m["working_dir"]); d != "" {
			h = append(h, Field{"workingDir", d})
		}
		if env := keyValues(m["environment"]); len(env) > 0 {
			h = append(h, Field{"environment", env})
		}
		if isTrue(m["privileged"]) {
			h = append(h, Field{"privileged", true})
		}
		for _, k := range sortedKeys(m) {
			switch k {
			case "command", "user", "working_dir", "environment", "privileged":
			default:
				p.warn("services.%s.%s[%d].%s", svc, key, i, k)
			}
		}
		out = append(out, h)
	}
	return out
}

// serviceLabels reads label_file files (KEY=VALUE lines, relative to the
// project directory, in order) and then labels, which win.
func (p *Project) serviceLabels(svc string, m map[string]any) Mapping {
	labels := Mapping{}
	for _, f := range asStrings(m["label_file"]) {
		path := f
		if !filepath.IsAbs(path) {
			path = filepath.Join(p.dir, path)
		}
		vars, err := LoadDotEnv(path)
		if err != nil {
			p.warn("services.%s.label_file %s could not be read", svc, f)
			continue
		}
		for k, v := range vars {
			labels[k] = v
		}
	}
	for k, v := range stringMap(m["labels"]) {
		labels[k] = v
	}
	return labels
}

// blkioDeviceLimits converts a blkio_config device list ({path, rate} or
// {path, weight} entries) to device path to limit: a data size for byte
// rates, a number otherwise.
func blkioDeviceLimits(key string, v any, warn func(string, ...any)) Mapping {
	out := Mapping{}
	list, _ := v.([]any)
	for _, e := range list {
		m := asMap(e)
		path := str(m["path"])
		value := m["rate"]
		if key == "weight_device" {
			value = m["weight"]
		}
		switch {
		case path == "":
			warn("blkio_config.%s entry without a path", key)
		case strings.HasSuffix(key, "_bps"):
			if size, ok := dataSize(value); ok {
				out[path] = size
			} else {
				warn("blkio_config.%s %s rate %q", key, path, str(value))
			}
		default:
			n, err := strconv.Atoi(str(value))
			if err != nil || n <= 0 || (key == "weight_device" && (n < 10 || n > 1000)) {
				warn("blkio_config.%s %s %q", key, path, str(value))
				continue
			}
			out[path] = n
		}
	}
	return out
}

// gpus converts gpus ("all" or a list of requests) and
// deploy.resources.reservations.devices to GpuRequest objects.
func (p *Project) gpus(svc string, gpus, devices any) Listing {
	var out Listing
	if str(gpus) == "all" {
		out = append(out, Object{{"count", "all"}})
	} else if list, ok := gpus.([]any); ok {
		for i, e := range list {
			if g, ok := p.gpuRequest(fmt.Sprintf("services.%s.gpus[%d]", svc, i), asMap(e)); ok {
				out = append(out, g)
			}
		}
	}
	list, _ := devices.([]any)
	for i, e := range list {
		if g, ok := p.gpuRequest(fmt.Sprintf("services.%s.deploy.resources.reservations.devices[%d]", svc, i), asMap(e)); ok {
			out = append(out, g)
		}
	}
	return out
}

func (p *Project) gpuRequest(where string, m map[string]any) (Object, bool) {
	var g Object
	switch c := str(m["count"]); {
	case c == "all":
		g = append(g, Field{"count", "all"})
	case c != "":
		n, err := strconv.Atoi(c)
		if err != nil || n <= 0 {
			p.warn("%s.count %q", where, c)
			return nil, false
		}
		g = append(g, Field{"count", n})
	}
	if ids := asStrings(m["device_ids"]); len(ids) > 0 {
		if m["count"] != nil {
			p.warn("%s has both count and device_ids", where)
			return nil, false
		}
		g = append(g, Field{"deviceIds", toListing(ids)})
	}
	if d := str(m["driver"]); d != "" {
		g = append(g, Field{"driver", d})
	}
	if caps := asStrings(m["capabilities"]); len(caps) > 0 && !(len(caps) == 1 && caps[0] == "gpu") {
		g = append(g, Field{"capabilities", toListing(caps)})
	}
	if o := keyValues(m["options"]); len(o) > 0 {
		g = append(g, Field{"options", o})
	}
	for _, k := range sortedKeys(m) {
		switch k {
		case "count", "device_ids", "driver", "capabilities", "options":
		default:
			p.warn("%s.%s", where, k)
		}
	}
	if g == nil {
		g = Object{{"count", "all"}}
	}
	return g, true
}

// envRead is Pkl reading an environment variable when the configuration is
// evaluated, so its value isn't written into main.pkl.
func envRead(name string) Raw {
	return Raw(fmt.Sprintf("read(%s)", strconv.Quote("env:"+name)))
}

// serviceUploads converts a service's inline and environment configs and
// secrets into container uploads, at Compose's default targets (/<name> for
// configs, /run/secrets/<name> for secrets) with mode 0444 unless the entry
// gives one. secret reports whether any is a secret, which makes the
// uploads sensitive.
func (p *Project) serviceUploads(svc string, m map[string]any) (out Listing, secret bool) {
	for _, kind := range []string{"configs", "secrets"} {
		for _, e := range asList(m[kind]) {
			source, target, mode := str(e), "", any(nil)
			entry := asMap(e)
			if entry != nil {
				source, target, mode = str(entry["source"]), str(entry["target"]), entry["mode"]
			}
			content, ok := p.inline[kind+"."+source]
			if !ok {
				continue
			}
			for _, k := range sortedKeys(entry) {
				if k != "source" && k != "target" && k != "mode" {
					p.warn("services.%s.%s.%s.%s", svc, kind, source, k)
				}
			}
			if target == "" {
				target = source
			}
			if !strings.HasPrefix(target, "/") {
				if kind == "secrets" {
					target = "/run/secrets/" + target
				} else {
					target = "/" + target
				}
			}
			perm, err := fileMode(mode)
			if err != nil {
				p.warn("services.%s.%s.%s.mode (%v)", svc, kind, source, err)
				perm = 0o444
			}
			out = append(out, Object{{"path", target}, {"content", content}, {"mode", Raw(fmt.Sprintf("0o%o", perm))}})
			secret = secret || kind == "secrets"
		}
	}
	return out, secret
}

// fileMode reads a Compose file mode: a number (YAML may already have read
// 0440 as octal) or an octal string; 0444 when unset.
func fileMode(v any) (int64, error) {
	switch m := v.(type) {
	case nil:
		return 0o444, nil
	case int:
		return int64(m), nil
	case string:
		n, err := strconv.ParseInt(strings.TrimPrefix(m, "0o"), 8, 64)
		if err != nil {
			return 0, fmt.Errorf("not an octal mode: %q", m)
		}
		return n, nil
	default:
		return 0, fmt.Errorf("not a mode: %v", v)
	}
}
