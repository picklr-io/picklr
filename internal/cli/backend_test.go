package cli

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBackendRecord(t *testing.T) {
	dir := t.TempDir()
	s3 := map[string]string{"type": "s3", "bucket": "b", "key": "k"}

	require.NoError(t, recordBackend(dir, s3))
	got, err := readBackendRecord(dir)
	require.NoError(t, err)
	assert.Equal(t, s3, got)

	info, err := os.Stat(backendRecordPath(dir))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())

	// Going back to local state removes the record.
	require.NoError(t, recordBackend(dir, nil))
	assert.NoFileExists(t, backendRecordPath(dir))
	got, err = readBackendRecord(dir)
	require.NoError(t, err)
	assert.Nil(t, got)
}
