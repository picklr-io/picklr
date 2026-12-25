package e2e

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestLocalFileDecode feeds a field of a YAML settings file into a
// resource, and plans an update when the field changes.
func TestLocalFileDecode(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "settings.yaml"), []byte("app:\n  greeting: hello\n"), 0o644))
	writeConfig(t, dir, `amends "picklr:/Config.pkl"
import "picklr:/local/Data.pkl"
import "picklr:/local/File.pkl"

local settings = new Data.File { name = "settings"; path = "settings.yaml"; decode = "yaml" }
data { settings }
resources {
  new File.File { name = "greeting"; path = "out/greeting.txt"; content = settings.output("decoded.app.greeting") }
}
`)
	out, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	got, err := os.ReadFile(filepath.Join(dir, "out", "greeting.txt"))
	require.NoError(t, err)
	assert.Equal(t, "hello", string(got))

	require.NoError(t, os.WriteFile(filepath.Join(dir, "settings.yaml"), []byte("app:\n  greeting: bonjour\n"), 0o644))
	out, err = run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	got, err = os.ReadFile(filepath.Join(dir, "out", "greeting.txt"))
	require.NoError(t, err)
	assert.Equal(t, "bonjour", string(got))
}
