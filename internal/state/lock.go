package state

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Lock acquires a file lock on the state to prevent concurrent modifications.
func (m *Manager) Lock() error {
	lockPath := m.lockPath()
	if err := os.MkdirAll(filepath.Dir(lockPath), 0755); err != nil {
		return fmt.Errorf("failed to create lock directory: %w", err)
	}

	// A lock whose holder has exited is removed; a live one is never taken
	// over, however long it has been held.
	if _, err := os.Stat(lockPath); err == nil {
		fields := m.readLockFile()
		if !m.lockIsStale(fields) {
			return m.lockedError()
		}
		// Remove it only if it is still the same lock.
		if again := m.readLockFile(); again["id"] == fields["id"] && again["pid"] == fields["pid"] {
			os.Remove(lockPath)
		}
	}

	m.lockID = NewLineage()
	host, _ := os.Hostname()
	content := fmt.Sprintf("id=%s\nwho=%s\ntime=%s\npid=%d\nhost=%s\n", m.lockID, lockOwner(), time.Now().UTC().Format(time.RFC3339), os.Getpid(), host)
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

// legacyLockMaxAge is how old a lock file that doesn't name its holder's
// process must be before it counts as stale.
const legacyLockMaxAge = 24 * time.Hour

// lockIsStale reports whether the lock file's holder has gone: it ran on
// this host and its process has exited. A lock file from an older version,
// which doesn't record the host, is stale once it is over a day old. Locks
// held from other hosts are never stale: release them with force-unlock.
func (m *Manager) lockIsStale(fields map[string]string) bool {
	pid, err := strconv.Atoi(fields["pid"])
	if fields["host"] == "" || err != nil || pid <= 0 {
		info, err := os.Stat(m.lockPath())
		return err == nil && time.Since(info.ModTime()) > legacyLockMaxAge
	}
	host, _ := os.Hostname()
	return fields["host"] == host && !processAlive(pid)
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
