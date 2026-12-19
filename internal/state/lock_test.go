package state

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestManagerLockAndForceUnlock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.pkl")
	a, b := NewManager(path, nil), NewManager(path, nil)

	require.NoError(t, a.Lock())
	err := b.Lock()
	var locked *LockedError
	require.ErrorAs(t, err, &locked)
	assert.NotEmpty(t, locked.ID)
	assert.Contains(t, locked.Who, "pid")

	assert.Error(t, b.ForceUnlock("wrong"))
	require.NoError(t, b.ForceUnlock(locked.ID))
	require.NoError(t, b.Lock())

	// a's deferred Unlock must not release b's lock.
	require.NoError(t, a.Unlock())
	assert.FileExists(t, path+".lock")
	require.NoError(t, b.Unlock())
	assert.NoFileExists(t, path+".lock")

	assert.ErrorContains(t, b.ForceUnlock("x"), "not locked")
}

func TestManagerForceUnlockOldLockFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.pkl")
	require.NoError(t, os.WriteFile(path+".lock", []byte("pid=1\ntime=2026-01-01T00:00:00Z\n"), 0o644))
	m := NewManager(path, nil)
	err := m.Lock()
	var locked *LockedError
	require.ErrorAs(t, err, &locked)
	assert.Equal(t, path+".lock", locked.ID)
	require.NoError(t, m.ForceUnlock(locked.ID))
}
