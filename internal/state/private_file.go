package state

import (
	"fmt"
	"os"
	"path/filepath"
)

// PrivateFileMode is the mode of files that can hold secrets: state, state
// backups, saved plans and the audit log. Only the owner can read them.
const PrivateFileMode os.FileMode = 0o600

// WritePrivateFile writes data to path readable only by its owner. It writes
// a temporary file in the same directory and renames it over path, so the
// file is never left half-written and an existing file's looser mode is
// replaced (os.WriteFile keeps the mode of a file that exists).
func WritePrivateFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			tmp.Close()
			os.Remove(name)
		}
	}()
	if err := tmp.Chmod(PrivateFileMode); err != nil {
		return fmt.Errorf("failed to set mode of %s: %w", name, err)
	}
	if _, err := tmp.Write(data); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(name, path); err != nil {
		return err
	}
	ok = true
	return nil
}
