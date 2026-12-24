package state

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestKeyFromEnv(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "key")
	require.NoError(t, os.WriteFile(file, []byte("from-file\n"), 0o600))

	t.Setenv(EncryptionKeyEnvVar, "")
	t.Setenv(EncryptionKeyEnvVar+"_FILE", "")
	key, err := EncryptionKey()
	require.NoError(t, err)
	assert.Equal(t, "", key)

	t.Setenv(EncryptionKeyEnvVar+"_FILE", file)
	key, err = EncryptionKey()
	require.NoError(t, err)
	assert.Equal(t, "from-file", key, "trailing newline dropped")

	t.Setenv(EncryptionKeyEnvVar, "from-env")
	_, err = EncryptionKey()
	assert.ErrorContains(t, err, "both")

	restore := UseKey("override")
	key, err = EncryptionKey()
	require.NoError(t, err)
	assert.Equal(t, "override", key)
	restore()
	_, err = EncryptionKey()
	assert.Error(t, err, "override restored")

	t.Setenv(EncryptionKeyEnvVar, "")
	require.NoError(t, os.WriteFile(file, []byte("\n"), 0o600))
	_, err = EncryptionKey()
	assert.ErrorContains(t, err, "empty")
	t.Setenv(EncryptionKeyEnvVar+"_FILE", filepath.Join(dir, "missing"))
	_, err = EncryptionKey()
	assert.ErrorContains(t, err, "failed to read")
}
