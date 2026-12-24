package cli

import (
	"context"
	"github.com/picklr-io/picklr/internal/logging"

	"errors"
	"fmt"
	"os"
	"time"

	"github.com/picklr-io/picklr/internal/state"
)

// lockTimeout is how long commands wait for a state lock another process
// holds (--lock-timeout); 0 fails at once.
var lockTimeout time.Duration

// lockEnabled is false with --lock=false: commands then neither take nor
// release the state lock.
var lockEnabled = true

// lockRetryInterval is how often a held lock is tried again.
var lockRetryInterval = time.Second

// lockState takes the state lock, retrying while another process holds it
// until lockTimeout has passed or ctx is done (an interrupt), and returns
// the function that releases it.
// With --lock=false it takes nothing and the release does nothing, so a
// lock another process holds is left alone.
func lockState(ctx context.Context, b state.Backend) (unlock func() error, err error) {
	if !lockEnabled {
		warnLockDisabled()
		return func() error { return nil }, nil
	}
	deadline := time.Now().Add(lockTimeout)
	announced := false
	for {
		err := b.Lock()
		var locked *state.LockedError
		if err == nil {
			warnUnlocked(b)
			logging.Logger().Debug("state lock taken", "workspace", currentWorkspace())
			return func() error {
				err := b.Unlock()
				logging.Logger().Debug("state lock released", "workspace", currentWorkspace(), "error", err)
				return err
			}, nil
		}
		if !errors.As(err, &locked) || !time.Now().Before(deadline) {
			return nil, err
		}
		if !announced {
			fmt.Fprintf(os.Stderr, "State is locked; waiting up to %s for it...\n", lockTimeout)
			announced = true
		}
		wait := lockRetryInterval
		if left := time.Until(deadline); left < wait {
			wait = left
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("stopped waiting for the state lock: %w", ctx.Err())
		case <-time.After(wait):
		}
	}
}

var lockWarned bool

// warnUnlocked says once per command when the backend is configured without
// locking, so taking the lock locked nothing.
func warnUnlocked(b state.Backend) {
	if lockWarned {
		return
	}
	if reason := state.UnlockedReason(b); reason != "" {
		lockWarned = true
		fmt.Fprintf(os.Stderr, "Warning: %s.\n", reason)
	}
}

// warnLockDisabled says once per command that the state isn't locked.
func warnLockDisabled() {
	if lockWarned {
		return
	}
	lockWarned = true
	fmt.Fprintln(os.Stderr, "Warning: --lock=false: state is not locked, so another process can change it at the same time.")
}

// checkLockFlags rejects --lock=false with --lock-timeout, which would
// have nothing to wait for.
func checkLockFlags() error {
	if !lockEnabled && lockTimeout > 0 {
		return fmt.Errorf("--lock-timeout can't be used with --lock=false")
	}
	return nil
}

// resolveLockTimeout returns --lock-timeout when it was given, else
// PICKLR_LOCK_TIMEOUT (a Go duration such as 2m), else flagValue.
func resolveLockTimeout(flagSet bool, flagValue time.Duration, getenv func(string) string) (time.Duration, error) {
	v := getenv("PICKLR_LOCK_TIMEOUT")
	if flagSet || v == "" {
		return flagValue, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil || d < 0 {
		return 0, fmt.Errorf("PICKLR_LOCK_TIMEOUT must be a duration such as 30s or 2m, not %q", v)
	}
	return d, nil
}
