package e2e

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestLockFalse checks that --lock=false neither takes nor releases the
// state lock, so a lock another process holds is left alone.
func TestLockFalse(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	writeConfig(t, dir, `amends "picklr:/Config.pkl"
import "picklr:/null/Resource.pkl" as Null

resources { new Null.Resource { name = "a" } }
`)
	lock := filepath.Join(dir, ".picklr", "state.pkl.lock")
	require.NoError(t, os.WriteFile(lock, []byte("id=held\nwho=another test\n"), 0644))

	out, err := run(t, dir, "apply", "--auto-approve")
	require.Error(t, err)
	assert.Contains(t, out, "state is locked")

	for _, args := range [][]string{
		{"apply", "--auto-approve"},
		{"taint", "null_resource.a"},
		{"untaint", "null_resource.a"},
		{"refresh"},
		{"state", "mv", "null_resource.a", "null_resource.b"},
		{"state", "rm", "null_resource.b"},
		{"apply", "--auto-approve"},
		{"destroy", "--auto-approve"},
	} {
		out := mustRun(t, dir, append(args, "--lock=false")...)
		assert.Contains(t, out, "--lock=false: state is not locked", "%v", args)
		held, err := os.ReadFile(lock)
		require.NoError(t, err, "%v released another process's lock", args)
		assert.Contains(t, string(held), "id=held")
	}
	assert.NotContains(t, mustRun(t, dir, "state", "list", "--lock=false"), "null_resource")

	out, err = run(t, dir, "apply", "--auto-approve", "--lock=false", "--lock-timeout", "5s")
	require.Error(t, err)
	assert.Contains(t, out, "--lock-timeout can't be used with --lock=false")

	// Without the flag the lock is still respected.
	out, err = run(t, dir, "destroy", "--auto-approve")
	require.Error(t, err)
	assert.Contains(t, out, "state is locked")
}
