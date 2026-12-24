package e2e

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestPreventDestroy checks that preventDestroy, recorded in state, stops
// picklr destroy and removing the resource from the configuration, until a
// configuration that turns it off has been applied.
func TestPreventDestroy(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	const head = `amends "picklr:/Config.pkl"
import "picklr:/null/Resource.pkl" as Null

resources {
  new Null.Resource { name = "b" }
`
	plain := head + `  new Null.Resource { name = "a" }
}
`
	protected := head + `  new Null.Resource { name = "a"; lifecycle { preventDestroy = true } }
}
`
	unprotected := head + `  new Null.Resource { name = "a"; lifecycle { preventDestroy = false } }
}
`
	without := head + "}\n"

	// Turning protection on for a resource already in state is a change.
	writeConfig(t, dir, plain)
	mustRun(t, dir, "apply", "--auto-approve")
	writeConfig(t, dir, protected)
	out := mustRun(t, dir, "plan")
	assert.Contains(t, out, "null_resource.a will be protected from destroy")
	_, code := exitCode(t, dir, "plan", "--detailed-exitcode")
	assert.Equal(t, 2, code)
	mustRun(t, dir, "apply", "--auto-approve")
	data, err := os.ReadFile(filepath.Join(dir, ".picklr", "state.pkl"))
	require.NoError(t, err)
	assert.Contains(t, string(data), "preventDestroy = true")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// destroy refuses as a whole; unprotected resources can be targeted.
	out, err = run(t, dir, "destroy", "--auto-approve")
	require.Error(t, err)
	assert.Contains(t, out, "refusing to destroy null_resource.a: preventDestroy is set")
	out = mustRun(t, dir, "state", "list")
	assert.Contains(t, out, "null_resource.b")
	mustRun(t, dir, "destroy", "--auto-approve", "--target", "null_resource.b")

	// Removing the resource from the configuration doesn't lift it.
	writeConfig(t, dir, without)
	out, err = run(t, dir, "plan")
	require.Error(t, err)
	assert.Contains(t, out, "refusing to destroy null_resource.a")

	// Turning it off and applying does.
	writeConfig(t, dir, unprotected)
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "null_resource.a will no longer be protected from destroy")
	mustRun(t, dir, "apply", "--auto-approve")
	writeConfig(t, dir, without)
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "null_resource.a will be destroyed")
	mustRun(t, dir, "destroy", "--auto-approve")
	out = mustRun(t, dir, "state", "list")
	assert.NotContains(t, out, "null_resource.a")
}
