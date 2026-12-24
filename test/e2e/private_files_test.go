package e2e

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestPrivateFiles checks that files that can hold secrets are readable only
// by their owner, including a state file created before that rule.
func TestPrivateFiles(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("file modes")
	}
	dir := t.TempDir()
	mustRun(t, dir, "init")
	statePath := filepath.Join(dir, ".picklr", "state.pkl")
	mode := func(path string) os.FileMode {
		t.Helper()
		info, err := os.Stat(path)
		require.NoError(t, err)
		return info.Mode().Perm()
	}
	assert.Equal(t, os.FileMode(0o600), mode(statePath), "init")

	// An older, world-readable state is tightened when it is next written.
	require.NoError(t, os.Chmod(statePath, 0o644))
	writeConfig(t, dir, fmt.Sprintf(nullConfig, "1"))
	mustRun(t, dir, "plan", "-o", "plan.json")
	assert.Equal(t, os.FileMode(0o600), mode(filepath.Join(dir, "plan.json")), "saved plan")
	mustRun(t, dir, "apply", "plan.json")
	assert.Equal(t, os.FileMode(0o600), mode(statePath), "state after apply")
	assert.Equal(t, os.FileMode(0o600), mode(filepath.Join(dir, ".picklr", "audit.log")), "audit log")

	writeConfig(t, dir, fmt.Sprintf(nullConfig, "2"))
	mustRun(t, dir, "apply", "--auto-approve")
	backups, err := filepath.Glob(filepath.Join(dir, ".picklr", "backups", "default", "state-*.pkl"))
	require.NoError(t, err)
	require.NotEmpty(t, backups)
	for _, b := range backups {
		assert.Equal(t, os.FileMode(0o600), mode(b), b)
	}
}
