package plugin

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDiscover(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("executable bits")
	}
	first, second := t.TempDir(), t.TempDir()
	t.Setenv("PATH", t.TempDir())
	assert.Empty(t, Discover("demo", []string{first, second}))

	require.NoError(t, os.WriteFile(filepath.Join(first, "picklr-provider-demo"), nil, 0o644))
	assert.Empty(t, Discover("demo", []string{first, second}), "a file that isn't executable is skipped")

	require.NoError(t, os.WriteFile(filepath.Join(second, "picklr-provider-demo"), nil, 0o755))
	assert.Equal(t, filepath.Join(second, "picklr-provider-demo"), Discover("demo", []string{"", first, second}))

	require.NoError(t, os.Chmod(filepath.Join(first, "picklr-provider-demo"), 0o755))
	assert.Equal(t, filepath.Join(first, "picklr-provider-demo"), Discover("demo", []string{first, second}), "earlier directories win")

	onPath := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(onPath, "picklr-provider-other"), nil, 0o755))
	t.Setenv("PATH", onPath)
	assert.Equal(t, filepath.Join(onPath, "picklr-provider-other"), Discover("other", []string{first}))
}
