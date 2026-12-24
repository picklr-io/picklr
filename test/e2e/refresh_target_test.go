package e2e

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestRefreshTarget checks that refresh reads only targeted resources and
// what they depend on.
func TestRefreshTarget(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	writeConfig(t, dir, `amends "picklr:/Config.pkl"
import "picklr:/null/Resource.pkl" as Null

local base = new Null.Resource { name = "base" }
resources {
  base
  new Null.Resource { name = "web"; triggers { ["base"] = base.output("id") } }
  new Null.Resource { name = "other" }
}
`)
	mustRun(t, dir, "apply", "--auto-approve")

	out := mustRun(t, dir, "refresh", "--target", "null_resource.web")
	assert.Contains(t, out, "Refreshing 2 of 3 resource(s) (--target)")
	assert.Contains(t, out, "null_resource.web: OK")
	assert.Contains(t, out, "null_resource.base: OK", "dependencies are refreshed too")
	assert.NotContains(t, out, "null_resource.other")

	out = mustRun(t, dir, "plan", "--refresh-only", "--target", "null_resource.o*")
	assert.Contains(t, out, "Refreshing 1 of 3 resource(s) (--target)")
	assert.Contains(t, out, "null_resource.other: OK")

	out = mustRun(t, dir, "refresh")
	assert.Contains(t, out, "Refreshing 3 resource(s)")

	out, err := run(t, dir, "refresh", "--target", "null_resource.nope")
	require.Error(t, err)
	assert.Contains(t, out, `target "null_resource.nope" matches no resource in state`)
	assert.Contains(t, mustRun(t, dir, "state", "list"), "Total: 3 resource(s)")
}
