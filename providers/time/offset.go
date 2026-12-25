package time

import (
	"encoding/json"
	"fmt"
	gotime "time"
)

// OffsetConfig is a time_offset's configuration.
type OffsetConfig struct {
	BaseRFC3339   string            `json:"baseRfc3339"`
	OffsetYears   int               `json:"offsetYears"`
	OffsetMonths  int               `json:"offsetMonths"`
	OffsetDays    int               `json:"offsetDays"`
	OffsetHours   int               `json:"offsetHours"`
	OffsetMinutes int               `json:"offsetMinutes"`
	OffsetSeconds int               `json:"offsetSeconds"`
	Triggers      map[string]string `json:"triggers"`
}

// OffsetState records the offset time and the base it was computed from.
type OffsetState struct {
	Timestamp
	BaseRFC3339 string `json:"base_rfc3339"`
}

// offsetSettings change the offset in place, from the recorded base.
var offsetSettings = map[string]bool{
	"offsetYears": true, "offsetMonths": true, "offsetDays": true,
	"offsetHours": true, "offsetMinutes": true, "offsetSeconds": true,
}

func (c OffsetConfig) apply(base gotime.Time) gotime.Time {
	return base.AddDate(c.OffsetYears, c.OffsetMonths, c.OffsetDays).
		Add(gotime.Duration(c.OffsetHours)*gotime.Hour +
			gotime.Duration(c.OffsetMinutes)*gotime.Minute +
			gotime.Duration(c.OffsetSeconds)*gotime.Second)
}

// applyOffset records a new base (the configured one, or now), or, given
// the prior state (an in-place update of the offsets), keeps the recorded
// base.
func (p *Provider) applyOffset(config, prior []byte) (any, error) {
	var c OffsetConfig
	if err := json.Unmarshal(config, &c); err != nil {
		return nil, fmt.Errorf("failed to unmarshal config: %w", err)
	}
	var base gotime.Time
	if len(prior) > 0 {
		var st OffsetState
		if err := json.Unmarshal(prior, &st); err != nil {
			return nil, fmt.Errorf("failed to unmarshal prior state: %w", err)
		}
		t, err := gotime.Parse(gotime.RFC3339, st.BaseRFC3339)
		if err != nil {
			return nil, fmt.Errorf("recorded base %q: %w", st.BaseRFC3339, err)
		}
		base = t
	} else {
		t, err := p.baseTime(c.BaseRFC3339)
		if err != nil {
			return nil, err
		}
		base = t.UTC().Truncate(gotime.Second)
	}
	return OffsetState{Timestamp: timestamp(c.apply(base)), BaseRFC3339: base.UTC().Format(gotime.RFC3339)}, nil
}
