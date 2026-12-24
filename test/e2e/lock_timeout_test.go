package e2e

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestLockTimeout checks that a command fails at once on a held state lock,
// and with --lock-timeout waits for it to be released.
func TestLockTimeout(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	writeConfig(t, dir, `amends "picklr:/Config.pkl"
import "picklr:/null/Resource.pkl" as Null

resources { new Null.Resource { name = "a" } }
`)
	lock := filepath.Join(dir, ".picklr", "state.pkl.lock")
	hold := func() {
		require.NoError(t, os.WriteFile(lock, []byte("id=held\nwho=another test\n"), 0644))
	}

	hold()
	out, err := run(t, dir, "apply", "--auto-approve")
	require.Error(t, err)
	assert.Contains(t, out, "state is locked")

	out, err = run(t, dir, "apply", "--auto-approve", "--lock-timeout", "2s")
	require.Error(t, err, "the lock is still held after the timeout")
	assert.Contains(t, out, "waiting up to 2s")
	assert.Contains(t, out, "state is locked")

	// Released while the command waits: it goes ahead.
	go func() {
		time.Sleep(2 * time.Second)
		_ = os.Remove(lock)
	}()
	start := time.Now()
	out = mustRun(t, dir, "apply", "--auto-approve", "--lock-timeout", "30s")
	assert.Contains(t, out, "Apply complete")
	assert.Less(t, time.Since(start), 20*time.Second)
	_, err = os.Stat(lock)
	assert.True(t, os.IsNotExist(err), "the lock is released after apply")
}
