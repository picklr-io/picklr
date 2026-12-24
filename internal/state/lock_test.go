package state

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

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

func TestManagerLockStaleness(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.pkl")
	host, _ := os.Hostname()
	m := NewManager(path, nil)
	write := func(content string, age time.Duration) {
		require.NoError(t, os.WriteFile(path+".lock", []byte(content), 0o600))
		at := time.Now().Add(-age)
		require.NoError(t, os.Chtimes(path+".lock", at, at))
	}
	var locked *LockedError

	// A live holder on this host keeps its lock, however old.
	write(fmt.Sprintf("id=live\npid=%d\nhost=%s\n", os.Getpid(), host), 48*time.Hour)
	require.ErrorAs(t, m.Lock(), &locked)
	assert.Equal(t, "live", locked.ID)

	// An exited holder on this host doesn't.
	exited := exec.Command("true")
	require.NoError(t, exited.Run())
	write(fmt.Sprintf("id=gone\npid=%d\nhost=%s\n", exited.Process.Pid, host), time.Minute)
	require.NoError(t, m.Lock())
	require.NoError(t, m.Unlock())

	// A holder on another host keeps its lock.
	write("id=remote\npid=1\nhost=some-other-host\n", 48*time.Hour)
	require.ErrorAs(t, m.Lock(), &locked)

	// A lock file from an older version is stale after a day, not before.
	write("id=old\nwho=pid 1 on x\ntime=2026-01-01T00:00:00Z\n", time.Hour)
	require.ErrorAs(t, m.Lock(), &locked)
	write("id=old\nwho=pid 1 on x\ntime=2026-01-01T00:00:00Z\n", 25*time.Hour)
	require.NoError(t, m.Lock())
	content, err := os.ReadFile(path + ".lock")
	require.NoError(t, err)
	assert.Contains(t, string(content), fmt.Sprintf("pid=%d\n", os.Getpid()))
	assert.Contains(t, string(content), "host="+host)
	require.NoError(t, m.Unlock())
}
