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

// TestStateRekey checks that state rekey encrypts plain state, moves state
// and backups from one key to another, and decrypts them again.
func TestStateRekey(t *testing.T) {
	dir := t.TempDir()
	_, err := run(t, dir, "init")
	require.NoError(t, err)
	writeConfig(t, dir, fmt.Sprintf(nullConfig, "v1"))
	out, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	writeConfig(t, dir, fmt.Sprintf(nullConfig, "v2"))
	out, err = run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)

	statePath := filepath.Join(dir, ".picklr", "state.pkl")
	readState := func() string {
		data, err := os.ReadFile(statePath)
		require.NoError(t, err)
		return string(data)
	}
	backups := func() []string {
		files, err := filepath.Glob(filepath.Join(dir, ".picklr", "backups", "default", "state-*.pkl"))
		require.NoError(t, err)
		require.NotEmpty(t, files)
		var contents []string
		for _, f := range files {
			data, err := os.ReadFile(f)
			require.NoError(t, err)
			contents = append(contents, string(data))
		}
		return contents
	}
	serial := func(env []string) string {
		out, err := runEnv(t, dir, env, "state", "list")
		require.NoError(t, err, out)
		return out
	}
	listed := serial(nil)

	// No new key: refused.
	out, err = run(t, dir, "state", "rekey", "--auto-approve")
	require.Error(t, err)
	assert.Contains(t, out, "PICKLR_STATE_ENCRYPTION_KEY")

	// Plain to key A.
	keyA := []string{"PICKLR_STATE_ENCRYPTION_KEY=key-a"}
	out, err = runEnv(t, dir, keyA, "state", "rekey", "--auto-approve")
	require.NoError(t, err, out)
	assert.Contains(t, out, "backup(s)")
	assert.True(t, strings.HasPrefix(readState(), "# PICKLR_ENCRYPTED_STATE v2"))
	for _, b := range backups() {
		assert.True(t, strings.HasPrefix(b, "# PICKLR_ENCRYPTED_STATE v2"), b)
	}
	assert.Equal(t, listed, serial(keyA))
	before := readState()

	// The wrong old key is refused and nothing changes.
	out, err = runEnv(t, dir, []string{"PICKLR_STATE_ENCRYPTION_KEY_OLD=nope", "PICKLR_STATE_ENCRYPTION_KEY=key-b"}, "state", "rekey", "--auto-approve")
	require.Error(t, err)
	assert.Contains(t, out, "PICKLR_STATE_ENCRYPTION_KEY_OLD")
	assert.Equal(t, before, readState())

	// Key A to key B: A no longer opens it.
	keyB := []string{"PICKLR_STATE_ENCRYPTION_KEY=key-b"}
	out, err = runEnv(t, dir, []string{"PICKLR_STATE_ENCRYPTION_KEY_OLD=key-a", "PICKLR_STATE_ENCRYPTION_KEY=key-b"}, "state", "rekey", "--auto-approve")
	require.NoError(t, err, out)
	assert.NotContains(t, out, "Warning")
	assert.Equal(t, listed, serial(keyB))
	_, err = runEnv(t, dir, keyA, "state", "list")
	assert.Error(t, err)
	out, err = runEnv(t, dir, keyB, "state", "backups")
	require.NoError(t, err, out)
	assert.NotContains(t, out, "error")
	out, err = runEnv(t, dir, keyB, "plan")
	require.NoError(t, err, out)
	assert.Contains(t, out, "No changes")

	// Back to plain text.
	out, err = runEnv(t, dir, []string{"PICKLR_STATE_ENCRYPTION_KEY_OLD=key-b"}, "state", "rekey", "--decrypt", "--auto-approve")
	require.NoError(t, err, out)
	assert.False(t, strings.HasPrefix(readState(), "# PICKLR_ENCRYPTED_STATE"))
	for _, b := range backups() {
		assert.False(t, strings.HasPrefix(b, "# PICKLR_ENCRYPTED_STATE"), b)
	}
	assert.Equal(t, listed, serial(nil))
}

// TestStateRekeyAllWorkspaces checks that --all-workspaces rekeys every
// workspace, and that running it again skips what is done.
func TestStateRekeyAllWorkspaces(t *testing.T) {
	dir := t.TempDir()
	keyA := []string{"PICKLR_STATE_ENCRYPTION_KEY=key-a"}
	_, err := runEnv(t, dir, keyA, "init")
	require.NoError(t, err)
	writeConfig(t, dir, fmt.Sprintf(nullConfig, "v1"))
	for _, ws := range []string{"default", "staging", "prod"} {
		env := append([]string{"PICKLR_WORKSPACE=" + ws}, keyA...)
		if ws != "default" {
			out, err := runEnv(t, dir, keyA, "workspace", "new", ws)
			require.NoError(t, err, out)
		}
		out, err := runEnv(t, dir, env, "apply", "--auto-approve")
		require.NoError(t, err, out)
	}

	rekey := []string{"PICKLR_STATE_ENCRYPTION_KEY_OLD=key-a", "PICKLR_STATE_ENCRYPTION_KEY=key-b"}
	out, err := runEnv(t, dir, rekey, "state", "rekey", "--all-workspaces", "--auto-approve")
	require.NoError(t, err, out)
	assert.NotContains(t, out, "Warning")
	for _, ws := range []string{"default", "staging", "prod"} {
		assert.Contains(t, out, fmt.Sprintf("Workspace %q: wrote state", ws))
		out, err := runEnv(t, dir, []string{"PICKLR_WORKSPACE=" + ws, "PICKLR_STATE_ENCRYPTION_KEY=key-b"}, "plan")
		require.NoError(t, err, out)
		assert.Contains(t, out, "No changes", ws)
	}

	out, err = runEnv(t, dir, rekey, "state", "rekey", "--all-workspaces", "--auto-approve")
	require.NoError(t, err, out)
	assert.Equal(t, 3, strings.Count(out, "already written with the new key"), out)
}
