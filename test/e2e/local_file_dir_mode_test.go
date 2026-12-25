package e2e

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestLocalFileDirectoryMode creates a file's missing directories with
// directoryMode.
func TestLocalFileDirectoryMode(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, `amends "picklr:/Config.pkl"
import "picklr:/local/File.pkl"

resources {
  new File.SensitiveFile { name = "key"; path = "secrets/ssh/id"; content = "k"; directoryMode = 0o700 }
}
`)
	out, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	for _, d := range []string{"secrets", "secrets/ssh"} {
		info, err := os.Stat(filepath.Join(dir, d))
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o700), info.Mode().Perm(), d)
	}
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes", out)
}
