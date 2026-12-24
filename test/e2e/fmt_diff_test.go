package e2e

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestFmtDiff checks fmt --diff output, that --check --diff writes
// nothing, and that state under .picklr is left alone.
func TestFmtDiff(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	messy := "amends \"picklr:/Config.pkl\"  \n\n\n\noutputs { [\"a\"] = \"b\" }"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "main.pkl"), []byte(messy), 0o644))
	statePath := filepath.Join(dir, ".picklr", "state.pkl")
	state, err := os.ReadFile(statePath)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(statePath, append(state, []byte("  \n\n\n")...), 0o644))

	out, err := run(t, dir, "fmt", "--check", "--diff")
	require.Error(t, err)
	assert.Contains(t, out, "--- main.pkl\n+++ main.pkl (formatted)\n")
	assert.Contains(t, out, "-amends \"picklr:/Config.pkl\"  ⏎\n")
	assert.Contains(t, out, "+amends \"picklr:/Config.pkl\"\n")
	assert.Contains(t, out, "1 file(s) not formatted")
	assert.NotContains(t, out, "state.pkl")
	data, err := os.ReadFile(filepath.Join(dir, "main.pkl"))
	require.NoError(t, err)
	assert.Equal(t, messy, string(data), "--check must not write")

	out = mustRun(t, dir, "fmt", "--diff")
	assert.Contains(t, out, "main.pkl: formatted")
	out = mustRun(t, dir, "fmt", "--check")
	assert.Contains(t, out, "properly formatted")
	after, err := os.ReadFile(statePath)
	require.NoError(t, err)
	assert.Equal(t, string(append(state, []byte("  \n\n\n")...)), string(after), "fmt must not touch .picklr")
}
