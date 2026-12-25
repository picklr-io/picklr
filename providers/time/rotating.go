package time

import (
	"encoding/json"
	"fmt"
	gotime "time"
)

// RotatingConfig is a time_rotating's configuration.
type RotatingConfig struct {
	RFC3339         string            `json:"rfc3339"`
	RotationDays    int               `json:"rotationDays"`
	RotationHours   int               `json:"rotationHours"`
	RotationMinutes int               `json:"rotationMinutes"`
	RotationRFC3339 string            `json:"rotationRfc3339"`
	Triggers        map[string]string `json:"triggers"`
}

// RotatingState is the recorded time and when it rotates.
type RotatingState struct {
	Timestamp
	RotationRFC3339 string `json:"rotation_rfc3339"`
}

// rotationSettings change the rotation time in place.
var rotationSettings = map[string]bool{"rotationDays": true, "rotationHours": true, "rotationMinutes": true, "rotationRfc3339": true}

// rotation is when a time recorded at base rotates.
func (c RotatingConfig) rotation(base gotime.Time) (gotime.Time, error) {
	if c.RotationRFC3339 != "" {
		t, err := gotime.Parse(gotime.RFC3339, c.RotationRFC3339)
		if err != nil {
			return gotime.Time{}, fmt.Errorf("rotationRfc3339 %q is not an RFC 3339 time", c.RotationRFC3339)
		}
		return t, nil
	}
	period := gotime.Duration(c.RotationDays)*24*gotime.Hour + gotime.Duration(c.RotationHours)*gotime.Hour + gotime.Duration(c.RotationMinutes)*gotime.Minute
	if period <= 0 {
		return gotime.Time{}, fmt.Errorf("set rotationDays, rotationHours, rotationMinutes or rotationRfc3339")
	}
	return base.Add(period), nil
}

// applyRotating records a new time, or, given the prior state (an in-place
// update of the rotation settings), keeps the recorded time and moves the
// rotation.
func (p *Provider) applyRotating(config, prior []byte) (any, error) {
	var c RotatingConfig
	if err := json.Unmarshal(config, &c); err != nil {
		return nil, fmt.Errorf("failed to unmarshal config: %w", err)
	}
	var base gotime.Time
	if len(prior) > 0 {
		var st RotatingState
		if err := json.Unmarshal(prior, &st); err != nil {
			return nil, fmt.Errorf("failed to unmarshal prior state: %w", err)
		}
		t, err := gotime.Parse(gotime.RFC3339, st.RFC3339)
		if err != nil {
			return nil, fmt.Errorf("recorded time %q: %w", st.RFC3339, err)
		}
		base = t
	} else {
		t, err := p.baseTime(c.RFC3339)
		if err != nil {
			return nil, err
		}
		base = t
	}
	rot, err := c.rotation(base)
	if err != nil {
		return nil, err
	}
	return RotatingState{Timestamp: timestamp(base), RotationRFC3339: rot.UTC().Format(gotime.RFC3339)}, nil
}

// rotationDue reports whether a recorded time_rotating's rotation time has
// passed.
func (p *Provider) rotationDue(prior []byte) bool {
	var st RotatingState
	if err := json.Unmarshal(prior, &st); err != nil {
		return false
	}
	rot, err := gotime.Parse(gotime.RFC3339, st.RotationRFC3339)
	return err == nil && !p.now().Before(rot)
}

// AlwaysPlan asks the engine to plan time_rotating resources even with
// unchanged inputs, so a passed rotation time replaces them.
func (p *Provider) AlwaysPlan(resourceType string) bool {
	return resourceType == "time_rotating"
}
