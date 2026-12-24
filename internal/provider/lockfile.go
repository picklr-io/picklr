package provider

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// LockFile records the SHA-256 of each provider plugin a project has used,
// relative to the project directory. A plugin whose checksum differs is
// refused until the lock is updated, so swapping the executable on the
// search path can't silently change what an apply does.
const LockFile = ".picklr/providers.lock"

// Lock is the content of the lock file.
type Lock struct {
	Providers map[string]LockedPlugin `json:"providers"`
}

// LockedPlugin is one provider's entry.
type LockedPlugin struct {
	SHA256 string `json:"sha256"`
	// Path is where the plugin was found when it was locked, for people
	// reading the file; it isn't checked.
	Path string `json:"path,omitempty"`
}

// ReadLock reads the lock file in the project directory dir; a missing
// file is an empty lock.
func ReadLock(dir string) (*Lock, error) {
	lock := &Lock{Providers: map[string]LockedPlugin{}}
	data, err := os.ReadFile(filepath.Join(dir, LockFile))
	if errors.Is(err, os.ErrNotExist) {
		return lock, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", LockFile, err)
	}
	if err := json.Unmarshal(data, lock); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", LockFile, err)
	}
	if lock.Providers == nil {
		lock.Providers = map[string]LockedPlugin{}
	}
	return lock, nil
}

// WriteLock writes the lock file in the project directory dir.
func WriteLock(dir string, lock *Lock) error {
	data, err := json.MarshalIndent(lock, "", "  ")
	if err != nil {
		return err
	}
	path := filepath.Join(dir, LockFile)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}

// FileSHA256 returns the hex SHA-256 of the file at path.
func FileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// checkLock verifies the plugin at path for provider name against the lock
// file in dir, recording it when the lock has no entry for name. It reports
// whether it recorded one.
func checkLock(dir, name, path string) (recorded bool, err error) {
	sum, err := FileSHA256(path)
	if err != nil {
		return false, fmt.Errorf("checksumming provider plugin %s: %w", path, err)
	}
	lock, err := ReadLock(dir)
	if err != nil {
		return false, err
	}
	locked, ok := lock.Providers[name]
	if ok {
		if locked.SHA256 != sum {
			return false, fmt.Errorf("provider plugin %s (sha256 %s) doesn't match %s (sha256 %s): "+
				"if you trust the new plugin, run 'picklr providers lock %s' to record it", path, sum, LockFile, locked.SHA256, name)
		}
		return false, nil
	}
	lock.Providers[name] = LockedPlugin{SHA256: sum, Path: path}
	return true, WriteLock(dir, lock)
}
