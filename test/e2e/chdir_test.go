package e2e

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestChdir runs commands from another directory with --chdir and checks
// that state, main.pkl and relative paths all resolve in the target.
func TestChdir(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "infra", "prod")
	require.NoError(t, os.MkdirAll(dir, 0o755))

	mustRun(t, root, "--chdir", "infra/prod", "init")
	assert.DirExists(t, filepath.Join(dir, ".picklr"))
	assert.NoDirExists(t, filepath.Join(root, ".picklr"))

	writeConfig(t, dir, fmt.Sprintf(nullConfig, "1"))
	mustRun(t, root, "--chdir", "infra/prod", "plan", "-o", "plan.json")
	assert.FileExists(t, filepath.Join(dir, "plan.json"))
	mustRun(t, root, "--chdir", "infra/prod", "apply", "plan.json")

	out := mustRun(t, root, "--chdir", dir, "state", "list")
	assert.Contains(t, out, "null_resource.app")
	assert.Contains(t, mustRun(t, dir, "plan"), "No changes")

	out, err := run(t, root, "--chdir", "missing", "plan")
	require.Error(t, err)
	assert.Contains(t, out, "--chdir")
}
