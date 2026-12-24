package e2e

import (
	"encoding/json"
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

type stateBackup struct {
	Serial    int    `json:"serial"`
	Lineage   string `json:"lineage"`
	Resources int    `json:"resources"`
	Error     string `json:"error"`
}

// state restore makes a backup current under a new serial, backing up the
// state it replaces, so saved plans go stale and the restore can be undone.
func TestStateRestore(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	assert.Contains(t, mustRun(t, dir, "state", "backups"), "No state backups")
	writeConfig(t, dir, fmt.Sprintf(nullConfig, "1"))
	mustRun(t, dir, "apply", "--auto-approve")
	writeConfig(t, dir, fmt.Sprintf(nullConfig, "2"))
	mustRun(t, dir, "apply", "--auto-approve")
	mustRun(t, dir, "state", "rm", "null_resource.app")

	var backups []stateBackup
	require.NoError(t, json.Unmarshal([]byte(mustRun(t, dir, "state", "backups", "--json")), &backups))
	require.Len(t, backups, 2)
	assert.Equal(t, 2, backups[0].Serial, "newest first")
	assert.Equal(t, 2, backups[0].Resources)
	assert.Equal(t, 1, backups[1].Serial)
	assert.NotEmpty(t, backups[0].Lineage)
	assert.Contains(t, mustRun(t, dir, "state", "backups"), "serial 2")

	mustRun(t, dir, "plan", "-o", "before.plan")
	_, err := run(t, dir, "state", "restore", "7")
	require.Error(t, err)
	out, err := run(t, dir, "state", "restore", "2")
	require.Error(t, err, "restoring needs approval")
	assert.Contains(t, out, "--auto-approve")

	out = mustRun(t, dir, "state", "restore", "2", "--auto-approve")
	assert.Contains(t, out, "Restored backup 2 as serial 4")
	assert.Contains(t, mustRun(t, dir, "state", "list"), "null_resource.app")
	assert.Contains(t, mustRun(t, dir, "plan"), "No changes")
	_, err = run(t, dir, "apply", "before.plan")
	require.Error(t, err, "a plan saved before the restore is stale")
	assert.Equal(t, []string{"state-1.pkl", "state-2.pkl", "state-3.pkl"}, backupNames(t, dir, "default"),
		"the state the restore replaced is backed up")

	// A backup of another state's lineage needs --force.
	mustRun(t, dir, "workspace", "new", "other")
	mustRun(t, dir, "apply", "--auto-approve")
	mustRun(t, dir, "taint", "null_resource.db")
	mustRun(t, dir, "workspace", "select", "default")
	foreign, err := os.ReadFile(filepath.Join(dir, ".picklr", "backups", "other", "state-1.pkl"))
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".picklr", "backups", "default", "state-99.pkl"), foreign, 0o600))
	out, err = run(t, dir, "state", "restore", "99", "--auto-approve")
	require.Error(t, err)
	assert.Contains(t, out, "another state")
	mustRun(t, dir, "state", "restore", "99", "--auto-approve", "--force")

	entries := readAudit(t, dir)
	assert.Equal(t, "state.restore", entries[len(entries)-1].Operation)
}

// PICKLR_STATE_BACKUPS and --backups set how many backups to keep; "off"
// or 0 keeps none.
func TestStateBackupCount(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	writeConfig(t, dir, fmt.Sprintf(nullConfig, "1"))
	mustRun(t, dir, "apply", "--auto-approve")

	off := []string{"PICKLR_STATE_BACKUPS=off"}
	out, err := runEnv(t, dir, off, "taint", "null_resource.db")
	require.NoError(t, err, out)
	assert.Empty(t, backupNames(t, dir, "default"))

	for _, args := range [][]string{
		{"untaint", "null_resource.db"},
		{"taint", "null_resource.db"},
		{"untaint", "null_resource.db"},
	} {
		out, err := runEnv(t, dir, []string{"PICKLR_STATE_BACKUPS=2"}, args...)
		require.NoError(t, err, out)
	}
	assert.Equal(t, []string{"state-3.pkl", "state-4.pkl"}, backupNames(t, dir, "default"), "the newest two are kept")

	mustRun(t, dir, "taint", "--backups", "0", "null_resource.db")
	assert.Len(t, backupNames(t, dir, "default"), 2, "--backups 0 keeps no new backup")
	out, err = runEnv(t, dir, []string{"PICKLR_STATE_BACKUPS=1"}, "untaint", "--backups", "3", "null_resource.db")
	require.NoError(t, err, out)
	assert.Len(t, backupNames(t, dir, "default"), 3, "the flag wins over the environment")

	out, err = run(t, dir, "plan", "--backups", "many")
	require.Error(t, err)
	assert.Contains(t, out, "--backups")
}
