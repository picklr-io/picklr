package e2e

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type auditEntry struct {
	Operation string `json:"operation"`
	User      string `json:"user"`
	Workspace string `json:"workspace"`
	Serial    int    `json:"serial"`
	Changes   []struct {
		Address string `json:"address"`
		Action  string `json:"action"`
		Failed  bool   `json:"failed"`
	} `json:"changes"`
	Summary map[string]int `json:"summary"`
	Error   string         `json:"error"`
}

func readAudit(t *testing.T, dir string) []auditEntry {
	t.Helper()
	f, err := os.Open(filepath.Join(dir, ".picklr", "audit.log"))
	require.NoError(t, err)
	defer f.Close()
	var entries []auditEntry
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var e auditEntry
		require.NoError(t, json.Unmarshal(sc.Bytes(), &e), sc.Text())
		entries = append(entries, e)
	}
	return entries
}

// failingConfig's app references an attribute db won't have, so applying
// it creates db and then fails.
const failingConfig = `amends "picklr:/Config.pkl"
import "picklr:/null/Resource.pkl" as Null

resources {
  new Null.Resource { name = "db"; triggers { ["version"] = "1" } }
  new Null.Resource { name = "app"; dependsOn { "db" }; triggers { ["x"] = "ptr://null_resource/db/nope" } }
}
`

// Every command that changes state writes an audit entry with the serial
// it wrote; read-only commands and dry runs don't. A failed apply is
// logged with its error and the changes made before it failed.
func TestAuditLog(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	writeConfig(t, dir, failingConfig)

	_, err := run(t, dir, "apply", "--auto-approve")
	require.Error(t, err)
	entries := readAudit(t, dir)
	require.Len(t, entries, 1)
	failed := entries[0]
	assert.Equal(t, "apply", failed.Operation)
	assert.NotEmpty(t, failed.User)
	assert.Equal(t, "default", failed.Workspace)
	assert.Equal(t, 1, failed.Serial)
	assert.Contains(t, failed.Error, `no attribute "nope"`)
	require.Len(t, failed.Changes, 2)
	assert.Equal(t, "null_resource.db", failed.Changes[0].Address)
	assert.False(t, failed.Changes[0].Failed)
	assert.True(t, failed.Changes[1].Failed)
	assert.Equal(t, 2, failed.Summary["create"])

	writeConfig(t, dir, fmt.Sprintf(nullConfig, "1"))
	mustRun(t, dir, "apply", "--auto-approve")
	mustRun(t, dir, "plan")
	mustRun(t, dir, "state", "list")
	mustRun(t, dir, "taint", "--dry-run", "null_resource.db")
	mustRun(t, dir, "taint", "null_resource.db")
	mustRun(t, dir, "untaint", "null_resource.db")
	mustRun(t, dir, "state", "rm", "null_resource.app")
	mustRun(t, dir, "destroy", "--auto-approve")

	entries = readAudit(t, dir)
	var ops []string
	for _, e := range entries {
		ops = append(ops, e.Operation)
	}
	assert.Equal(t, []string{"apply", "apply", "taint", "untaint", "state.rm", "destroy"}, ops)
	for i := 1; i < len(entries); i++ {
		assert.Greater(t, entries[i].Serial, entries[i-1].Serial, "%s writes a newer serial", entries[i].Operation)
		assert.Empty(t, entries[i].Error)
	}
	destroy := entries[len(entries)-1]
	require.Len(t, destroy.Changes, 1)
	assert.Equal(t, "DELETE", destroy.Changes[0].Action)
}

// A saved plan made before a failed apply is stale afterwards: the failed
// apply recorded what it created under a new serial, so the plan can't
// create it again.
func TestFailedApplyStalesSavedPlans(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	writeConfig(t, dir, failingConfig)
	mustRun(t, dir, "plan", "-o", "saved.plan")
	_, err := run(t, dir, "apply", "--auto-approve")
	require.Error(t, err)

	out, err := run(t, dir, "apply", "saved.plan")
	require.Error(t, err)
	assert.Contains(t, out, "saved plan is stale")
}

// picklr audit prints the log, filtered by operation, time and count.
func TestAuditCommand(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	out := mustRun(t, dir, "audit")
	assert.Contains(t, out, "No audit entries.")

	writeConfig(t, dir, fmt.Sprintf(nullConfig, "1"))
	mustRun(t, dir, "apply", "--auto-approve")
	mustRun(t, dir, "taint", "null_resource.db")
	mustRun(t, dir, "apply", "--auto-approve")

	out = mustRun(t, dir, "audit")
	lines := strings.Split(strings.TrimSpace(out), "\n")
	require.Len(t, lines, 3)
	assert.Contains(t, lines[0], "  apply  workspace=default  user=")
	assert.Contains(t, lines[0], "create=2")
	assert.Contains(t, lines[1], "  taint  ")
	assert.Contains(t, lines[2], "replace=2", "db and app, which references it")

	out = mustRun(t, dir, "audit", "--operation", "taint")
	assert.Equal(t, 1, strings.Count(out, "\n"))
	out = mustRun(t, dir, "audit", "--operation", "apply", "--last", "1", "--json")
	var entries []auditEntry
	require.NoError(t, json.Unmarshal([]byte(out), &entries), out)
	require.Len(t, entries, 1)
	assert.Equal(t, 2, entries[0].Summary["replace"])
	out = mustRun(t, dir, "audit", "--since", "1h", "--json")
	require.NoError(t, json.Unmarshal([]byte(out), &entries), out)
	assert.Len(t, entries, 3)
	out = mustRun(t, dir, "audit", "--since", "2000-01-01T00:00:00Z", "--operation", "import", "--json")
	assert.Equal(t, "[]\n", out)

	_, err := run(t, dir, "audit", "--since", "yesterday")
	require.Error(t, err)
}

// PICKLR_AUDIT_LOG moves the audit log (picklr audit reads it there) or
// turns it off; a log that can't be written is a warning, not a failure.
func TestAuditLogEnv(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	writeConfig(t, dir, fmt.Sprintf(nullConfig, "1"))
	shared := filepath.Join(t.TempDir(), "logs", "picklr-audit.jsonl")

	env := []string{"PICKLR_AUDIT_LOG=" + shared}
	out, err := runEnv(t, dir, env, "apply", "--auto-approve")
	require.NoError(t, err, out)
	assert.FileExists(t, shared)
	assert.NoFileExists(t, filepath.Join(dir, ".picklr", "audit.log"))
	out, err = runEnv(t, dir, env, "audit")
	require.NoError(t, err, out)
	assert.Contains(t, out, "  apply  ")

	off := []string{"PICKLR_AUDIT_LOG=off"}
	out, err = runEnv(t, dir, off, "taint", "null_resource.db")
	require.NoError(t, err, out)
	assert.NoFileExists(t, filepath.Join(dir, ".picklr", "audit.log"))
	_, err = runEnv(t, dir, off, "audit")
	require.Error(t, err)

	// A directory can't be appended to: the untaint still succeeds.
	blocked := []string{"PICKLR_AUDIT_LOG=" + t.TempDir()}
	out, err = runEnv(t, dir, blocked, "untaint", "null_resource.db")
	require.NoError(t, err, out)
	assert.Contains(t, out, "Warning: couldn't write the audit log")
}
