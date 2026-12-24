package provider

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCheckLock(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(t.TempDir(), "picklr-provider-demo")
	require.NoError(t, os.WriteFile(exe, []byte("v1"), 0o755))

	recorded, err := checkLock(dir, "demo", exe)
	require.NoError(t, err)
	assert.True(t, recorded)
	lock, err := ReadLock(dir)
	require.NoError(t, err)
	assert.Equal(t, exe, lock.Providers["demo"].Path)
	sum, _ := FileSHA256(exe)
	assert.Equal(t, sum, lock.Providers["demo"].SHA256)

	recorded, err = checkLock(dir, "demo", exe)
	require.NoError(t, err)
	assert.False(t, recorded, "a matching plugin isn't recorded again")

	require.NoError(t, os.WriteFile(exe, []byte("v2"), 0o755))
	_, err = checkLock(dir, "demo", exe)
	assert.ErrorContains(t, err, "picklr providers lock demo")

	empty, err := ReadLock(t.TempDir())
	require.NoError(t, err)
	assert.Empty(t, empty.Providers)
	require.NoError(t, os.WriteFile(filepath.Join(dir, LockFile), []byte("{"), 0o644))
	_, err = ReadLock(dir)
	assert.Error(t, err)
}
