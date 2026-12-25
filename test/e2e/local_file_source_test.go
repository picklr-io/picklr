package e2e

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestLocalFileSource copies a file and updates the copy when the source
// is edited, with no configuration change.
func TestLocalFileSource(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "app.conf"), []byte("workers = 2\n"), 0o644))
	writeConfig(t, dir, `amends "picklr:/Config.pkl"
import "picklr:/local/File.pkl"

resources {
  new File.File { name = "copy"; path = "out/app.conf"; source = "app.conf" }
}
`)
	out, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	copyPath := filepath.Join(dir, "out", "app.conf")
	b, err := os.ReadFile(copyPath)
	require.NoError(t, err)
	assert.Equal(t, "workers = 2\n", string(b))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes", out)

	require.NoError(t, os.WriteFile(filepath.Join(dir, "app.conf"), []byte("workers = 4\n"), 0o644))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "# contents changed", out)
	out, err = run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	b, err = os.ReadFile(copyPath)
	require.NoError(t, err)
	assert.Equal(t, "workers = 4\n", string(b))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes", out)

	// content and source together are refused.
	writeConfig(t, dir, `amends "picklr:/Config.pkl"
import "picklr:/local/File.pkl"

resources {
  new File.File { name = "copy"; path = "out/app.conf"; source = "app.conf"; content = "x" }
}
`)
	_, err = run(t, dir, "validate")
	assert.Error(t, err)
}
