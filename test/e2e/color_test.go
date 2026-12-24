package e2e

import (
	"fmt"
	"os"
	"os/exec"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestColorWhenPiped checks that piped output has no ANSI codes unless
// FORCE_COLOR asks for them, and that NO_COLOR wins over FORCE_COLOR.
func TestColorWhenPiped(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	writeConfig(t, dir, fmt.Sprintf(nullConfig, "1"))

	plan := func(env ...string) string {
		cmd := exec.Command(picklrBin, "plan")
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), env...)
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, string(out))
		return string(out)
	}
	assert.NotContains(t, plan("NO_COLOR=", "FORCE_COLOR="), "\033[")
	assert.Contains(t, plan("NO_COLOR=", "FORCE_COLOR=1"), "\033[32m")
	assert.NotContains(t, plan("NO_COLOR=1", "FORCE_COLOR=1"), "\033[")
}
