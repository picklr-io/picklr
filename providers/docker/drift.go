package docker

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
)

// liveContainer returns a container's live values for the attributes its
// configuration can set. Env and labels include values the image provides;
// mergeLive keeps only the keys the configuration set.
func liveContainer(c container.InspectResponse) map[string]any {
	live := map[string]any{}
	if cfg := c.Config; cfg != nil {
		live["image"] = cfg.Image
		live["command"] = []string(cfg.Cmd)
		live["workingDir"] = cfg.WorkingDir
		live["user"] = cfg.User
		live["entrypoint"] = []string(cfg.Entrypoint)
		live["hostname"] = cfg.Hostname
		live["domainname"] = cfg.Domainname
		live["tty"] = cfg.Tty
		live["healthcheck"] = liveHealthcheck(cfg.Healthcheck)
		live["stdinOpen"] = cfg.OpenStdin
		live["stopSignal"] = cfg.StopSignal
		if cfg.StopTimeout != nil {
			live["stopTimeout"] = *cfg.StopTimeout
		} else {
			live["stopTimeout"] = 10 // Docker's default
		}
		env := map[string]string{}
		for _, kv := range cfg.Env {
			if k, v, ok := strings.Cut(kv, "="); ok {
				env[k] = v
			}
		}
		live["env"] = env
		live["labels"] = cfg.Labels
	}
	if st := c.State; st != nil {
		live["running"] = st.Running && !st.Restarting
	}
	if hc := c.HostConfig; hc != nil {
		live["restart"] = string(hc.RestartPolicy.Name)
		live["memory"] = hc.Memory
		live["cpus"] = float64(hc.NanoCPUs) / 1e9
		live["memoryReservation"] = hc.MemoryReservation
		live["memorySwap"] = hc.MemorySwap
		if hc.PidsLimit != nil {
			live["pidsLimit"] = *hc.PidsLimit
		}
		ports := map[string]int{}
		for port, bindings := range hc.PortBindings {
			for _, b := range bindings {
				if port.Proto() == network.TCP && b.HostPort != "" {
					ports[b.HostPort] = int(port.Num())
				}
			}
		}
		live["ports"] = ports
		live["publish"] = livePublish(hc.PortBindings)
		live["mounts"] = liveMounts(hc.Mounts)
		live["ulimits"] = liveUlimits(hc.Ulimits)
		live["shmSize"] = hc.ShmSize
		live["sysctls"] = hc.Sysctls
		live["devices"] = liveDevices(hc.Devices)
		dns := []string{}
		for _, a := range hc.DNS {
			dns = append(dns, a.String())
		}
		live["dns"] = dns
		live["dnsSearch"] = hc.DNSSearch
		live["dnsOptions"] = hc.DNSOptions
		live["extraHosts"] = liveExtraHosts(hc.ExtraHosts)
		live["capAdd"] = []string(hc.CapAdd)
		live["capDrop"] = []string(hc.CapDrop)
		live["privileged"] = hc.Privileged
		live["readOnly"] = hc.ReadonlyRootfs
		live["securityOpt"] = hc.SecurityOpt
		live["init"] = hc.Init != nil && *hc.Init
		live["networkMode"] = string(hc.NetworkMode)
		live["cpuShares"] = hc.CPUShares
		live["cpuPeriod"] = hc.CPUPeriod
		live["cpuQuota"] = hc.CPUQuota
		live["blkioWeight"] = hc.BlkioWeight
		liveBlkioDevices(live, hc.Resources)
		live["oomScoreAdj"] = hc.OomScoreAdj
		// Docker discards the OOM-killer opt-out and swappiness (leaving
		// them unset) where cgroup v2 can't apply them, so they are
		// compared only when recorded.
		if hc.OomKillDisable != nil {
			live["oomKillDisable"] = *hc.OomKillDisable
		}
		if hc.MemorySwappiness != nil {
			live["memorySwappiness"] = *hc.MemorySwappiness
		}
		live["volumes"] = []string(hc.Binds)
		live["secrets"] = []string(hc.Binds)
		live["logging"] = map[string]any{"driver": hc.LogConfig.Type, "options": hc.LogConfig.Config}
		live["cpusetCpus"] = hc.CpusetCpus
		live["groupAdd"] = []string(hc.GroupAdd)
		live["pidMode"] = string(hc.PidMode)
		live["ipcMode"] = string(hc.IpcMode)
		live["usernsMode"] = string(hc.UsernsMode)
		live["utsMode"] = string(hc.UTSMode)
		live["links"] = liveLinks(hc.Links)
		live["cgroupnsMode"] = string(hc.CgroupnsMode)
		live["deviceCgroupRules"] = hc.DeviceCgroupRules
		live["annotations"] = hc.Annotations
		live["gpus"] = liveGpus(hc.DeviceRequests)
		live["tmpfs"] = hc.Tmpfs
		live["cgroupParent"] = hc.CgroupParent
		live["runtime"] = hc.Runtime
		live["volumesFrom"] = []string(hc.VolumesFrom)
	}
	if ns := c.NetworkSettings; ns != nil {
		names, aliases := liveNetworks(ns.Networks)
		live["networks"] = names
		live["ipv4Address"], live["macAddress"] = liveAddresses(ns.Networks)
		live["networkAliases"] = aliases
	}
	return live
}

// mergeLive returns the recorded inputs with live values for the attributes
// the configuration sets. Maps (env, labels) are compared only on the keys
// the configuration sets, since Docker adds its own (the image's env and
// labels). Nil inputsJSON means nothing was recorded, so there is nothing to
// compare.
func mergeLive(inputsJSON []byte, live map[string]any) ([]byte, error) {
	if len(inputsJSON) == 0 || len(live) == 0 {
		return nil, nil
	}
	var inputs map[string]any
	if err := json.Unmarshal(inputsJSON, &inputs); err != nil {
		return nil, fmt.Errorf("failed to unmarshal inputs: %w", err)
	}
	for k, v := range live {
		if k == "running" {
			// A stopped container is drift unless it is meant to exit
			// (mustRun = false, or attach): recording running = false, which the
			// configuration never sets, makes the next plan replace it,
			// and apply starts it again.
			if v == false && inputs["mustRun"] != false && inputs["attach"] != true {
				inputs["running"] = false
			}
			continue
		}
		recorded, ok := inputs[k]
		if !ok || recorded == nil || recorded == "" || hasReference(recorded) {
			// Recorded inputs keep ptr:// references unresolved, so they
			// can't be compared with live values.
			continue
		}
		switch k {
		case "env", "labels", "annotations", "ports", "driverOpts", "extraHosts", "ulimits", "sysctls", "options":
			// A port published by publish is a binding too, so ports
			// compares only its own host ports.
			inputs[k] = subset(recorded, v)
		case "publish":
			inputs[k] = matchPublish(recorded, v)
		case "networks", "networkAliases", "securityOpt", "dnsSearch", "dnsOptions", "groupAdd", "tags", "deviceCgroupRules":
			inputs[k] = containsAll(recorded, v)
		case "dns":
			inputs[k] = matchAddresses(recorded, v)
		case "devices":
			inputs[k] = matchDevices(recorded, v)
		case "mounts":
			inputs[k] = matchMounts(recorded, v)
		case "volumes":
			inputs[k] = matchVolumes(recorded, v)
		case "secrets":
			inputs[k] = matchSecrets(recorded, v)
		case "logging":
			inputs[k] = matchLogging(recorded, v)
		case "healthcheck":
			inputs[k] = matchHealthcheck(recorded, v)
		case "ipv4Address", "macAddress":
			inputs[k] = matchOne(recorded, v)
		case "stopSignal":
			// Docker keeps the signal as given; "SIGTERM" and "TERM" are
			// the same.
			if r, ok := recorded.(string); ok && sameSignal(r, fmt.Sprint(v)) {
				continue
			}
			inputs[k] = v
		case "platform":
			inputs[k] = matchPlatform(recorded, v)
		case "blkioWeight":
			// Docker discards the weight (with a warning) where the kernel
			// doesn't support IO weights, and an update can't set it to 0,
			// so a live 0 means it wasn't applied, not that it changed.
			if w, ok := v.(uint16); ok && w == 0 {
				continue
			}
			inputs[k] = v
		case "blkioWeightDevice", "blkioDeviceReadBps", "blkioDeviceWriteBps", "blkioDeviceReadIops", "blkioDeviceWriteIops":
			// Like the OOM settings, Docker drops device limits the
			// kernel can't apply, so none read back isn't drift.
			if m, ok := v.(map[string]uint64); ok && len(m) == 0 {
				continue
			}
			inputs[k] = v
		case "capAdd", "capDrop":
			inputs[k] = matchCapabilities(recorded, v)
		case "ipam":
			inputs[k] = matchIPAM(recorded, v)
		default:
			// Round-trip through JSON so values compare like the recorded ones.
			b, _ := json.Marshal(v)
			var norm any
			if json.Unmarshal(b, &norm) == nil {
				inputs[k] = norm
			}
		}
	}
	return json.Marshal(inputs)
}

// subset returns the live values of the keys in recorded; a key missing from
// live is left out, which shows as drift.
func subset(recorded, live any) map[string]any {
	rec, _ := recorded.(map[string]any)
	lv := map[string]any{}
	switch m := live.(type) {
	case map[string]string:
		for k, v := range m {
			lv[k] = v
		}
	case map[string]any:
		lv = m
	case map[string]int:
		// Numbers compare as JSON decodes the recorded ones.
		for k, v := range m {
			lv[k] = float64(v)
		}
	}
	out := map[string]any{}
	for k := range rec {
		if v, ok := lv[k]; ok {
			out[k] = v
		}
	}
	return out
}

// hasReference reports whether a recorded value holds a ptr:// reference.
func hasReference(v any) bool {
	b, err := json.Marshal(v)
	return err == nil && strings.Contains(string(b), "ptr://")
}

// matchCapabilities compares capability lists ignoring case and the CAP_
// prefix, since the daemon records "NET_ADMIN" as "CAP_NET_ADMIN".
func matchCapabilities(recorded, live any) any {
	norm := func(s string) string { return strings.TrimPrefix(strings.ToUpper(s), "CAP_") }
	var names []string
	switch l := live.(type) {
	case []string:
		names = l
	case []any:
		for _, v := range l {
			if s, ok := v.(string); ok {
				names = append(names, s)
			}
		}
	}
	normalized := make([]any, len(names))
	for i, n := range names {
		normalized[i] = norm(n)
	}
	rec, _ := recorded.([]any)
	want := make([]any, len(rec))
	for i, r := range rec {
		s, _ := r.(string)
		want[i] = norm(s)
	}
	if got := containsAll(want, normalized); fmt.Sprint(got) == fmt.Sprint(want) && len(normalized) == len(want) {
		return recorded
	}
	return normalized
}

// sameSignal reports whether two signal names are the same signal, ignoring
// case and the SIG prefix.
func sameSignal(a, b string) bool {
	norm := func(s string) string { return strings.TrimPrefix(strings.ToUpper(s), "SIG") }
	return norm(a) == norm(b)
}
