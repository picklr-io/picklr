package cli

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseSince(t *testing.T) {
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	got, err := parseSince("2h", now)
	require.NoError(t, err)
	assert.Equal(t, now.Add(-2*time.Hour), got)
	got, err = parseSince("2026-12-01T00:00:00Z", now)
	require.NoError(t, err)
	assert.Equal(t, time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), got)
	_, err = parseSince("yesterday", now)
	assert.ErrorContains(t, err, "neither a duration")
}

func TestFilterAudit(t *testing.T) {
	entries := []AuditEntry{
		{Timestamp: "2026-12-24T10:00:00Z", Operation: "apply"},
		{Timestamp: "2026-12-24T11:00:00Z", Operation: "taint"},
		{Timestamp: "2026-12-24T12:00:00Z", Operation: "apply"},
		{Timestamp: "2026-12-24T13:00:00Z", Operation: "destroy"},
	}
	assert.Len(t, filterAudit(entries, nil, time.Time{}, 0), 4)
	got := filterAudit(entries, []string{"apply", "destroy"}, time.Time{}, 0)
	assert.Equal(t, []string{"apply", "apply", "destroy"}, operations(got))
	got = filterAudit(entries, nil, time.Date(2026, 12, 24, 11, 0, 0, 0, time.UTC), 0)
	assert.Equal(t, []string{"taint", "apply", "destroy"}, operations(got))
	got = filterAudit(entries, []string{"apply"}, time.Time{}, 1)
	require.Len(t, got, 1)
	assert.Equal(t, "2026-12-24T12:00:00Z", got[0].Timestamp)
	assert.Empty(t, filterAudit(entries, []string{"import"}, time.Time{}, 0))
}

func operations(entries []AuditEntry) []string {
	var ops []string
	for _, e := range entries {
		ops = append(ops, e.Operation)
	}
	return ops
}

func TestFormatAuditEntry(t *testing.T) {
	line := formatAuditEntry(AuditEntry{
		Timestamp: "2026-12-24T10:00:00Z", Operation: "apply", Workspace: "dev", User: "ci", Serial: 4,
		Summary: map[string]int{"create": 2, "update": 0, "delete": 1},
		Changes: []AuditChange{{Address: "a", Action: "CREATE"}, {Address: "b", Action: "CREATE", Failed: true}},
		Error:   "apply failed: boom",
	})
	assert.Equal(t, "2026-12-24T10:00:00Z  apply  workspace=dev  user=ci  serial=4  create=2  delete=1  failed=1  error: apply failed: boom", line)
}

func TestReadAuditLog(t *testing.T) {
	dir := t.TempDir()
	entries, err := readAuditLog(filepath.Join(dir, "missing.log"))
	require.NoError(t, err)
	assert.Empty(t, entries)

	path := filepath.Join(dir, "audit.log")
	require.NoError(t, os.WriteFile(path, []byte("{\"operation\":\"apply\"}\n\n{\"operation\":\"taint\"}\n"), 0o644))
	entries, err = readAuditLog(path)
	require.NoError(t, err)
	assert.Equal(t, []string{"apply", "taint"}, operations(entries))

	require.NoError(t, os.WriteFile(path, []byte("{\"operation\":\"apply\"}\nnot json\n"), 0o644))
	_, err = readAuditLog(path)
	assert.ErrorContains(t, err, "line 2")
}
