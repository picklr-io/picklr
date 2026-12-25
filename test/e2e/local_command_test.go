package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const localCommandConfig = `amends "picklr:/Config.pkl"
import "picklr:/local/Command.pkl"
import "picklr:/local/File.pkl"

resources {
  new Command.Command {
    name = "version"
    command { "sh"; "-c"; "echo run >> runs.log; echo v$VERSION" }
    environment { ["VERSION"] = "@V@" }
    destroyCommand { "sh"; "-c"; "echo destroyed >> runs.log" }
  }
  new File.File {
    name = "out"
    path = "version.txt"
    content = "ptr://local_command/version/stdout"
  }
}
`

// TestLocalCommand runs a command once, passes its output to another
// resource, runs it again when its configuration changes, and runs its
// destroy command.
func TestLocalCommand(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, strings.Replace(localCommandConfig, "@V@", "1", 1))
	out, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	b, err := os.ReadFile(filepath.Join(dir, "version.txt"))
	require.NoError(t, err)
	assert.Equal(t, "v1", string(b))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes", out)

	writeConfig(t, dir, strings.Replace(localCommandConfig, "@V@", "2", 1))
	out, err = run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	b, _ = os.ReadFile(filepath.Join(dir, "version.txt"))
	assert.Equal(t, "v2", string(b), "rerun, and its dependent updated")

	out, err = run(t, dir, "destroy", "--auto-approve")
	require.NoError(t, err, out)
	log, _ := os.ReadFile(filepath.Join(dir, "runs.log"))
	assert.Equal(t, "run\ndestroyed\nrun\ndestroyed\n", string(log))

	writeConfig(t, dir, `amends "picklr:/Config.pkl"
import "picklr:/local/Command.pkl"

resources {
  new Command.Command { name = "fails"; command { "sh"; "-c"; "echo boom >&2; exit 3" } }
}
`)
	out, err = run(t, dir, "apply", "--auto-approve")
	require.Error(t, err, out)
	assert.Contains(t, out, "exited with code 3", out)
	assert.Contains(t, out, "boom", out)
}
