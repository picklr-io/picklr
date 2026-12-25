package time

import (
	"context"
	"encoding/json"
	"fmt"
	gotime "time"
)

// SleepConfig is a time_sleep's configuration.
type SleepConfig struct {
	CreateDuration  string            `json:"createDuration"`
	DestroyDuration string            `json:"destroyDuration"`
	Triggers        map[string]string `json:"triggers"`
}

// SleepState records the durations; destroy needs destroy_duration.
type SleepState struct {
	CreateDuration  string `json:"create_duration,omitempty"`
	DestroyDuration string `json:"destroy_duration,omitempty"`
}

// sleepSettings change without replacing (or waiting).
var sleepSettings = map[string]bool{"createDuration": true, "destroyDuration": true}

// applySleep waits createDuration on create; an update only records the
// new durations.
func (p *Provider) applySleep(ctx context.Context, config, prior []byte) (any, error) {
	var c SleepConfig
	if err := json.Unmarshal(config, &c); err != nil {
		return nil, fmt.Errorf("failed to unmarshal config: %w", err)
	}
	st := SleepState{CreateDuration: c.CreateDuration, DestroyDuration: c.DestroyDuration}
	if _, err := parseDuration(c.DestroyDuration); err != nil {
		return nil, fmt.Errorf("destroyDuration: %w", err)
	}
	if len(prior) > 0 {
		return st, nil
	}
	d, err := parseDuration(c.CreateDuration)
	if err != nil {
		return nil, fmt.Errorf("createDuration: %w", err)
	}
	if err := p.sleep(ctx, d); err != nil {
		return nil, err
	}
	return st, nil
}

// destroySleep waits the recorded destroy_duration.
func (p *Provider) destroySleep(ctx context.Context, state []byte) error {
	var st SleepState
	if err := json.Unmarshal(state, &st); err != nil {
		return fmt.Errorf("failed to unmarshal state: %w", err)
	}
	d, err := parseDuration(st.DestroyDuration)
	if err != nil {
		return fmt.Errorf("destroy_duration: %w", err)
	}
	return p.sleep(ctx, d)
}

func parseDuration(s string) (gotime.Duration, error) {
	if s == "" {
		return 0, nil
	}
	return gotime.ParseDuration(s)
}

// sleep waits d, returning early with the context's error when it is
// cancelled.
func (p *Provider) sleep(ctx context.Context, d gotime.Duration) error {
	if d <= 0 {
		return nil
	}
	t := gotime.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return &interruptedError{ctx.Err()}
	}
}

// interruptedError is a wait cut short. It is permanent: the engine must
// not retry it because "deadline exceeded" looks transient.
type interruptedError struct{ err error }

func (e *interruptedError) Error() string   { return "wait interrupted: " + e.err.Error() }
func (e *interruptedError) Unwrap() error   { return e.err }
func (e *interruptedError) Permanent() bool { return true }
