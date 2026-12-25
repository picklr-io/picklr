package docker

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/moby/moby/api/types/container"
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
		ports := map[string]int{}
		for port, bindings := range hc.PortBindings {
			for _, b := range bindings {
				ports[b.HostPort] = int(port.Num())
			}
		}
		live["ports"] = ports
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
			// (mustRun = false): recording running = false, which the
			// configuration never sets, makes the next plan replace it,
			// and apply starts it again.
			if v == false && inputs["mustRun"] != false {
				inputs["running"] = false
			}
			continue
		}
		recorded, ok := inputs[k]
		if !ok || recorded == nil || recorded == "" {
			continue
		}
		switch k {
		case "env", "labels":
			inputs[k] = subset(recorded, v)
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
	var lv map[string]string
	switch m := live.(type) {
	case map[string]string:
		lv = m
	}
	out := map[string]any{}
	for k := range rec {
		if v, ok := lv[k]; ok {
			out[k] = v
		}
	}
	return out
}
