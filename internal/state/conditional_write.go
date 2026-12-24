package state

import (
	"errors"
	"fmt"
	"sync"
)

// ErrStateChanged is returned by a remote write that was refused because
// the stored state changed after this process read it.
var ErrStateChanged = errors.New("state was changed by another process since this command read it")

// stateChangedError says where, and that nothing was written.
func stateChangedError(location string) error {
	return fmt.Errorf("%w: %s was not written. Run the command again; with locking on (S3 useLockfile or dynamodbTable), this can't happen", ErrStateChanged, location)
}

// readVersion remembers the version (S3 ETag, GCS generation) of the
// stored state as this process last read or wrote it, so the next write can
// be made conditional on it: a write only replaces the state it was based
// on. Before any read, writes are unconditional.
type readVersion struct {
	mu      sync.Mutex
	known   bool
	missing bool // there was no stored state
	version string
}

func (v *readVersion) set(version string, missing bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.known, v.missing, v.version = true, missing, version
}

func (v *readVersion) get() (known, missing bool, version string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.known, v.missing, v.version
}

func (v *readVersion) clear() {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.known, v.missing, v.version = false, false, ""
}
