package e2e

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const localFileConfig = `amends "picklr:/Config.pkl"
import "picklr:/local/File.pkl"

resources {
  new File.File {
    name = "conf"
    path = "out/app.conf"
    content = "workers = 2\n"
    mode = 0o600
  }
}
`

// TestLocalFile writes a file, restores it after an edit outside Picklr,
// and removes it on destroy.
func TestLocalFile(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, localFileConfig)
	out, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	path := filepath.Join(dir, "out", "app.conf")
	b, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "workers = 2\n", string(b))
	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes", out)

	require.NoError(t, os.WriteFile(path, []byte("workers = 9\n"), 0o600))
	out = mustRun(t, dir, "plan", "--refresh")
	assert.Contains(t, out, "local_file.conf will be updated in-place", out)
	out, err = run(t, dir, "apply", "--auto-approve", "--refresh")
	require.NoError(t, err, out)
	b, _ = os.ReadFile(path)
	assert.Equal(t, "workers = 2\n", string(b), "restored")

	out, err = run(t, dir, "destroy", "--auto-approve")
	require.NoError(t, err, out)
	_, err = os.Stat(path)
	assert.True(t, os.IsNotExist(err), "removed")
}
