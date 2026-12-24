package cli

import (
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/picklr-io/picklr/internal/state"
)

// lockTimeout is how long commands wait for a state lock another process
// holds (--lock-timeout); 0 fails at once.
var lockTimeout time.Duration

// lockRetryInterval is how often a held lock is tried again.
var lockRetryInterval = time.Second

// lockState takes the state lock, retrying while another process holds it
// until lockTimeout has passed.
func lockState(b state.Backend) error {
	deadline := time.Now().Add(lockTimeout)
	announced := false
	for {
		err := b.Lock()
		var locked *state.LockedError
		if err == nil || !errors.As(err, &locked) || !time.Now().Before(deadline) {
			return err
		}
		if !announced {
			fmt.Fprintf(os.Stderr, "State is locked; waiting up to %s for it...\n", lockTimeout)
			announced = true
		}
		wait := lockRetryInterval
		if left := time.Until(deadline); left < wait {
			wait = left
		}
		time.Sleep(wait)
	}
}
