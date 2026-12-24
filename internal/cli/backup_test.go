package cli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPruneBackups(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []int{3, 12, 1, 7, 10} {
		require.NoError(t, os.WriteFile(backupFile(dir, n), nil, 0o600))
	}
	require.NoError(t, os.WriteFile(filepath.Join(dir, "notes.txt"), nil, 0o600))

	pruneBackups(dir, 3)
	serials, err := backupSerials(dir)
	require.NoError(t, err)
	assert.Equal(t, []int{7, 10, 12}, serials, "the oldest serials go, compared as numbers")
	_, err = os.Stat(filepath.Join(dir, "notes.txt"))
	assert.NoError(t, err, "other files are left alone")
}

func TestBackupSerial(t *testing.T) {
	n, ok := backupSerial("state-42.pkl")
	assert.True(t, ok)
	assert.Equal(t, 42, n)
	for _, name := range []string{"state-.pkl", "state-x.pkl", "state-4.pkl.dec", "other-4.pkl"} {
		_, ok := backupSerial(name)
		assert.False(t, ok, name)
	}
	serials, err := backupSerials(filepath.Join(t.TempDir(), "missing"))
	assert.NoError(t, err)
	assert.Empty(t, serials)
}

func TestResolveBackups(t *testing.T) {
	env := func(v string) func(string) string {
		return func(k string) string {
			if k == "PICKLR_STATE_BACKUPS" {
				return v
			}
			return ""
		}
	}
	defer func() { backupsFlag = "" }()

	n, err := resolveBackups(false, env(""))
	require.NoError(t, err)
	assert.Equal(t, defaultStateBackups, n)
	n, err = resolveBackups(false, env("3"))
	require.NoError(t, err)
	assert.Equal(t, 3, n)
	n, err = resolveBackups(false, env("OFF"))
	require.NoError(t, err)
	assert.Equal(t, 0, n)
	_, err = resolveBackups(false, env("-1"))
	assert.ErrorContains(t, err, "PICKLR_STATE_BACKUPS")

	backupsFlag = "5"
	n, err = resolveBackups(true, env("3"))
	require.NoError(t, err)
	assert.Equal(t, 5, n, "the flag wins")
	backupsFlag = "lots"
	_, err = resolveBackups(true, env(""))
	assert.ErrorContains(t, err, "--backups")
}
