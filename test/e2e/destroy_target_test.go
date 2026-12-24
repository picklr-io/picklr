package e2e

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestDestroyTargetTakesDependents checks that destroying a target also
// destroys the resources that depend on it, and leaves the rest.
func TestDestroyTargetTakesDependents(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	writeConfig(t, dir, `amends "picklr:/Config.pkl"
import "picklr:/null/Resource.pkl" as Null

local a = new Null.Resource { name = "a" }
local b = new Null.Resource { name = "b"; triggers { ["a"] = a.output("id") } }
resources {
  a
  b
  new Null.Resource { name = "c"; dependsOn { "null_resource.b" } }
  new Null.Resource { name = "other" }
}
data { new Null.Data { name = "settings"; values { ["k"] = "v" } } }
outputs { ["k"] = "ptr://null_data/settings/k"; ["fixed"] = "x" }
sensitiveOutputs { "fixed" }
`)
	mustRun(t, dir, "apply", "--auto-approve")

	out := mustRun(t, dir, "destroy", "--target", "null_resource.a", "--auto-approve")
	assert.Contains(t, out, "null_resource.a: Destruction complete")
	assert.Contains(t, out, "null_resource.b: Destruction complete")
	assert.Contains(t, out, "null_resource.c: Destruction complete")
	assert.NotContains(t, out, "null_resource.other")
	// Dependents go first.
	assert.Less(t, indexOf(out, "null_resource.c: Destroying"), indexOf(out, "null_resource.b: Destroying"))
	assert.Less(t, indexOf(out, "null_resource.b: Destroying"), indexOf(out, "null_resource.a: Destroying"))

	out = mustRun(t, dir, "state", "list")
	assert.Contains(t, out, "null_resource.other")
	assert.Contains(t, out, "Total: 1 resource(s), 1 data source(s)")

	// The rest of state is untouched: outputs and data source reads stay.
	assert.Equal(t, "v", mustRun(t, dir, "output", "k", "--raw"))
	out = mustRun(t, dir, "output")
	assert.Contains(t, out, "fixed = (sensitive value)")

	// A saved targeted destroy plan does the same.
	planFile := filepath.Join(dir, "destroy.json")
	out = mustRun(t, dir, "plan", "--destroy", "--target", "null_resource.other", "-o", planFile)
	assert.NotContains(t, out, "Changes to Outputs")
	mustRun(t, dir, "apply", planFile)
	assert.Equal(t, "v", mustRun(t, dir, "output", "k", "--raw"))
	assert.Contains(t, mustRun(t, dir, "state", "list"), "Total: 0 resource(s), 1 data source(s)")
}

func indexOf(s, sub string) int {
	return strings.Index(s, sub)
}
