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

func backupNames(t *testing.T, dir, workspace string) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(dir, ".picklr", "backups", workspace))
	if os.IsNotExist(err) {
		return nil
	}
	require.NoError(t, err)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// Each command that writes state first keeps the state it replaces, once
// per command, named by serial and per workspace; an empty state isn't
// kept.
func TestStateBackups(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	writeConfig(t, dir, fmt.Sprintf(nullConfig, "1"))

	mustRun(t, dir, "apply", "--auto-approve")
	assert.Empty(t, backupNames(t, dir, "default"), "the empty state from init isn't backed up")

	writeConfig(t, dir, fmt.Sprintf(nullConfig, "2"))
	mustRun(t, dir, "apply", "--auto-approve")
	assert.Equal(t, []string{"state-1.pkl"}, backupNames(t, dir, "default"), "apply backs up once, however often it writes")

	mustRun(t, dir, "state", "rm", "null_resource.app")
	assert.Equal(t, []string{"state-1.pkl", "state-2.pkl"}, backupNames(t, dir, "default"))
	backup, err := os.ReadFile(filepath.Join(dir, ".picklr", "backups", "default", "state-2.pkl"))
	require.NoError(t, err)
	assert.Contains(t, string(backup), `"app"`, "the backup holds the state before the removal")
	assert.Contains(t, string(backup), "serial = 2")

	mustRun(t, dir, "plan")
	mustRun(t, dir, "state", "list")
	assert.Len(t, backupNames(t, dir, "default"), 2, "read-only commands keep no backup")

	// Other workspaces keep their own backups.
	mustRun(t, dir, "workspace", "new", "dev")
	mustRun(t, dir, "apply", "--auto-approve")
	mustRun(t, dir, "taint", "null_resource.db")
	assert.Equal(t, []string{"state-1.pkl"}, backupNames(t, dir, "dev"))
	assert.Len(t, backupNames(t, dir, "default"), 2)
}

// Backups of encrypted state are encrypted too.
func TestStateBackupsEncrypted(t *testing.T) {
	dir := t.TempDir()
	env := []string{"PICKLR_STATE_ENCRYPTION_KEY=backup-test-key"}
	mustRun(t, dir, "init")
	writeConfig(t, dir, fmt.Sprintf(nullConfig, "1"))
	out, err := runEnv(t, dir, env, "apply", "--auto-approve")
	require.NoError(t, err, out)
	out, err = runEnv(t, dir, env, "taint", "null_resource.db")
	require.NoError(t, err, out)

	backup, err := os.ReadFile(filepath.Join(dir, ".picklr", "backups", "default", "state-1.pkl"))
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(string(backup), "# PICKLR_ENCRYPTED_STATE"), "backup is encrypted")
	assert.NotContains(t, string(backup), `"db"`)
}
