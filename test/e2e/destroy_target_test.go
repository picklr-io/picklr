package e2e

import (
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
	assert.Contains(t, out, "Total: 1 resource(s)")
}

func indexOf(s, sub string) int {
	return strings.Index(s, sub)
}
