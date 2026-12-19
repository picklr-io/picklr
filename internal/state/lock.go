package state

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Lock acquires a file lock on the state to prevent concurrent modifications.
func (m *Manager) Lock() error {
	lockPath := m.lockPath()
	if err := os.MkdirAll(filepath.Dir(lockPath), 0755); err != nil {
		return fmt.Errorf("failed to create lock directory: %w", err)
	}

	// Check if lock already exists
	if info, err := os.Stat(lockPath); err == nil {
		// If lock is older than 10 minutes, consider it stale
		if time.Since(info.ModTime()) > 10*time.Minute {
			os.Remove(lockPath)
		} else {
			return m.lockedError()
		}
	}

	m.lockID = NewLineage()
	content := fmt.Sprintf("id=%s\nwho=%s\ntime=%s\n", m.lockID, lockOwner(), time.Now().UTC().Format(time.RFC3339))
	f, err := os.OpenFile(lockPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if os.IsExist(err) {
		return m.lockedError()
	}
	if err != nil {
		return fmt.Errorf("failed to create lock file: %w", err)
	}
	defer f.Close()
	if _, err := f.WriteString(content); err != nil {
		return fmt.Errorf("failed to write lock file: %w", err)
	}
	return nil
}

// readLockFile returns the fields of the lock file.
func (m *Manager) readLockFile() map[string]string {
	fields := map[string]string{}
	data, err := os.ReadFile(m.lockPath())
	if err != nil {
		return fields
	}
	for _, line := range strings.Split(string(data), "\n") {
		if k, v, ok := strings.Cut(line, "="); ok {
			fields[k] = v
		}
	}
	return fields
}

func (m *Manager) lockedError() error {
	f := m.readLockFile()
	who := f["who"]
	if who == "" && f["pid"] != "" {
		who = "pid " + f["pid"]
	}
	id := f["id"]
	if id == "" {
		// Lock files from older versions have no ID; the path releases them.
		id = m.lockPath()
	}
	return &LockedError{ID: id, Who: who, Created: f["time"]}
}

// ForceUnlock removes the lock file if it holds the given lock ID (or, for
// lock files without an ID, if id is the lock file's path).
func (m *Manager) ForceUnlock(id string) error {
	f := m.readLockFile()
	if len(f) == 0 {
		return fmt.Errorf("state is not locked")
	}
	if f["id"] != id && !(f["id"] == "" && id == m.lockPath()) {
		return fmt.Errorf("the state lock has ID %q, not %q", f["id"], id)
	}
	if err := os.Remove(m.lockPath()); err != nil {
		return fmt.Errorf("failed to remove lock file: %w", err)
	}
	return nil
}

// Unlock releases the state lock this process holds.
func (m *Manager) Unlock() error {
	if m.lockID == "" {
		return nil
	}
	if f := m.readLockFile(); f["id"] != m.lockID {
		// Someone force-unlocked and relocked; leave their lock alone.
		m.lockID = ""
		return nil
	}
	m.lockID = ""
	lockPath := m.lockPath()
	if err := os.Remove(lockPath); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("failed to remove lock file: %w", err)
	}
	return nil
}

func (m *Manager) lockPath() string {
	return m.path + ".lock"
}
