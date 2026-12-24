package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestInitGitignore checks that init writes .picklr/.gitignore so git
// skips backups, plugins, the audit log and lock files but keeps state and
// providers.lock, and that init leaves an existing one alone.
func TestInitGitignore(t *testing.T) {
	dir := t.TempDir()
	out := mustRun(t, dir, "init")
	assert.Contains(t, out, "Created .picklr/.gitignore")
	path := filepath.Join(dir, ".picklr", ".gitignore")

	if _, err := exec.LookPath("git"); err == nil {
		git := func(args ...string) string {
			cmd := exec.Command("git", args...)
			cmd.Dir = dir
			out, _ := cmd.CombinedOutput()
			return string(out)
		}
		git("init", "-q")
		for _, f := range []string{"backups/default/state-1.pkl", "plugins/picklr-provider-x", "audit.log", "state.pkl.lock", ".state.pkl.tmp-123", "providers.lock", "state-dev.pkl"} {
			p := filepath.Join(dir, ".picklr", f)
			require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
			require.NoError(t, os.WriteFile(p, []byte("x"), 0o600))
		}
		ignored := git("check-ignore", ".picklr/backups/default/state-1.pkl", ".picklr/plugins/picklr-provider-x", ".picklr/audit.log", ".picklr/state.pkl.lock", ".picklr/.state.pkl.tmp-123", ".picklr/providers.lock", ".picklr/state.pkl", ".picklr/state-dev.pkl")
		for _, f := range []string{"backups/default/state-1.pkl", "plugins/picklr-provider-x", "audit.log", "state.pkl.lock", ".state.pkl.tmp-123"} {
			assert.Contains(t, ignored, ".picklr/"+f)
		}
		for _, f := range []string{"providers.lock", "state.pkl", "state-dev.pkl"} {
			assert.NotContains(t, strings.Fields(ignored), ".picklr/"+f)
		}
	}

	require.NoError(t, os.WriteFile(path, []byte("mine\n"), 0o644))
	out = mustRun(t, dir, "init")
	assert.NotContains(t, out, ".gitignore")
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "mine\n", string(data))
}
