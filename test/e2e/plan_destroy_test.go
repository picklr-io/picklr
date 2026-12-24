package e2e

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestPlanDestroy previews a destroy, saves it and applies the saved plan.
func TestPlanDestroy(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	writeConfig(t, dir, `amends "picklr:/Config.pkl"
import "picklr:/null/Resource.pkl" as Null

local a = new Null.Resource { name = "a" }
resources {
  a
  new Null.Resource { name = "b"; triggers { ["a"] = a.output("id") } }
  new Null.Resource { name = "other" }
}
outputs { ["a"] = a.output("id") }
`)
	mustRun(t, dir, "apply", "--auto-approve")

	// A targeted destroy plan takes dependents and changes nothing.
	out := mustRun(t, dir, "plan", "--destroy", "--target", "null_resource.a")
	assert.Contains(t, out, "null_resource.a will be destroyed")
	assert.Contains(t, out, "null_resource.b will be destroyed")
	assert.NotContains(t, out, "null_resource.other will be destroyed")
	assert.Contains(t, mustRun(t, dir, "state", "list"), "Total: 3 resource(s)")

	_, err := run(t, dir, "plan", "--destroy", "--detailed-exitcode")
	var exit interface{ ExitCode() int }
	require.ErrorAs(t, err, &exit)
	assert.Equal(t, 2, exit.ExitCode())

	_, err = run(t, dir, "plan", "--destroy", "--replace", "null_resource.a")
	require.Error(t, err)

	planFile := filepath.Join(dir, "destroy.json")
	out = mustRun(t, dir, "plan", "--destroy", "-o", planFile)
	assert.Contains(t, out, "Delete:  3")
	assert.Contains(t, out, "- a = ")
	mustRun(t, dir, "apply", planFile, "--auto-approve")
	out = mustRun(t, dir, "state", "list")
	assert.Contains(t, out, "No resources in state.")
	out = mustRun(t, dir, "plan", "--destroy", "--detailed-exitcode")
	assert.Contains(t, out, "No changes")
}
