package time

import (
	"encoding/json"
	"fmt"
	gotime "time"
)

// StaticConfig is a time_static's configuration.
type StaticConfig struct {
	RFC3339  string            `json:"rfc3339"`
	Triggers map[string]string `json:"triggers"`
}

// Timestamp is a recorded time and its parts, in UTC.
type Timestamp struct {
	RFC3339 string `json:"rfc3339"`
	Unix    int64  `json:"unix"`
	Year    int    `json:"year"`
	Month   int    `json:"month"`
	Day     int    `json:"day"`
	Hour    int    `json:"hour"`
	Minute  int    `json:"minute"`
	Second  int    `json:"second"`
}

func timestamp(t gotime.Time) Timestamp {
	t = t.UTC().Truncate(gotime.Second)
	return Timestamp{
		RFC3339: t.Format(gotime.RFC3339),
		Unix:    t.Unix(),
		Year:    t.Year(),
		Month:   int(t.Month()),
		Day:     t.Day(),
		Hour:    t.Hour(),
		Minute:  t.Minute(),
		Second:  t.Second(),
	}
}

// baseTime is the configured RFC 3339 time, or now.
func (p *Provider) baseTime(configured string) (gotime.Time, error) {
	if configured == "" {
		return p.now(), nil
	}
	t, err := gotime.Parse(gotime.RFC3339, configured)
	if err != nil {
		return gotime.Time{}, fmt.Errorf("rfc3339 %q is not an RFC 3339 time", configured)
	}
	return t, nil
}

func (p *Provider) applyStatic(config []byte) (any, error) {
	var c StaticConfig
	if err := json.Unmarshal(config, &c); err != nil {
		return nil, fmt.Errorf("failed to unmarshal config: %w", err)
	}
	t, err := p.baseTime(c.RFC3339)
	if err != nil {
		return nil, err
	}
	return timestamp(t), nil
}
