package e2e

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestEncryptionKeyFile checks that PICKLR_STATE_ENCRYPTION_KEY_FILE gives
// the key like the variable does, for state and state rekey.
func TestEncryptionKeyFile(t *testing.T) {
	dir := t.TempDir()
	keys := t.TempDir()
	keyA, keyB := filepath.Join(keys, "a"), filepath.Join(keys, "b")
	require.NoError(t, os.WriteFile(keyA, []byte("key-a\n"), 0o600))
	require.NoError(t, os.WriteFile(keyB, []byte("key-b"), 0o600))
	fileA := []string{"PICKLR_STATE_ENCRYPTION_KEY_FILE=" + keyA}

	_, err := runEnv(t, dir, fileA, "init")
	require.NoError(t, err)
	writeConfig(t, dir, fmt.Sprintf(nullConfig, "v1"))
	out, err := runEnv(t, dir, fileA, "apply", "--auto-approve")
	require.NoError(t, err, out)
	data, err := os.ReadFile(filepath.Join(dir, ".picklr", "state.pkl"))
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(string(data), "# PICKLR_ENCRYPTED_STATE v2"))

	// The file's key without its newline is the key.
	out, err = runEnv(t, dir, []string{"PICKLR_STATE_ENCRYPTION_KEY=key-a"}, "state", "list")
	require.NoError(t, err, out)
	assert.Contains(t, out, "null_resource.db")

	out, err = runEnv(t, dir, append(fileA, "PICKLR_STATE_ENCRYPTION_KEY=key-a"), "state", "list")
	require.Error(t, err)
	assert.Contains(t, out, "both PICKLR_STATE_ENCRYPTION_KEY and PICKLR_STATE_ENCRYPTION_KEY_FILE are set")

	out, err = runEnv(t, dir, nil, "state", "list")
	require.Error(t, err)
	assert.Contains(t, out, "PICKLR_STATE_ENCRYPTION_KEY_FILE")

	out, err = runEnv(t, dir, []string{
		"PICKLR_STATE_ENCRYPTION_KEY_OLD_FILE=" + keyA,
		"PICKLR_STATE_ENCRYPTION_KEY_FILE=" + keyB,
	}, "state", "rekey", "--auto-approve")
	require.NoError(t, err, out)
	out, err = runEnv(t, dir, []string{"PICKLR_STATE_ENCRYPTION_KEY=key-b"}, "plan")
	require.NoError(t, err, out)
	assert.Contains(t, out, "No changes")
}
