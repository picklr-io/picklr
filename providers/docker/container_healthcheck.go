package docker

import (
	"reflect"
	"time"

	"github.com/moby/moby/api/types/container"
)

// liveHealthcheck returns a container's healthcheck in the shape the
// configuration records it, with durations as Go duration strings,
// {"disable": true} when it turns off the image's (test NONE), or nil when it
// has none of its own.
func liveHealthcheck(hc *container.HealthConfig) map[string]any {
	if hc == nil || len(hc.Test) == 0 {
		return nil
	}
	if len(hc.Test) == 1 && hc.Test[0] == "NONE" {
		return map[string]any{"disable": true}
	}
	out := map[string]any{
		"test":        []any{},
		"interval":    hc.Interval.String(),
		"timeout":     hc.Timeout.String(),
		"startPeriod": hc.StartPeriod.String(),
		"retries":     hc.Retries,
	}
	test := make([]any, len(hc.Test))
	for i, t := range hc.Test {
		test[i] = t
	}
	out["test"] = test
	if hc.StartInterval != 0 {
		out["startInterval"] = hc.StartInterval.String()
	}
	return out
}

// matchHealthcheck returns the recorded healthcheck when the live one is the
// same (durations compared as durations: "1m" is "1m0s"), otherwise the live
// one, which shows as drift.
func matchHealthcheck(recorded, live any) any {
	rec, _ := recorded.(map[string]any)
	lv, _ := live.(map[string]any)
	if rec == nil || lv == nil {
		return live
	}
	if rec["disable"] == true || lv["disable"] == true {
		if rec["disable"] == lv["disable"] {
			return recorded
		}
		return live
	}
	if !reflect.DeepEqual(rec["test"], lv["test"]) || toFloat(rec["retries"]) != toFloat(lv["retries"]) {
		return live
	}
	for _, k := range []string{"interval", "timeout", "startPeriod", "startInterval"} {
		if !sameDuration(rec[k], lv[k]) {
			return live
		}
	}
	return recorded
}

// sameDuration compares two duration strings; unset and zero are the same.
func sameDuration(a, b any) bool {
	parse := func(v any) time.Duration {
		s, _ := v.(string)
		d, _ := time.ParseDuration(s)
		return d
	}
	return parse(a) == parse(b)
}
