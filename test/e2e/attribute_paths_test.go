package e2e

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestAttributePaths checks that references can name a value inside a
// map, both from a data source at plan time and from a resource at apply
// time, and that a path that doesn't exist is an error.
func TestAttributePaths(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	writeConfig(t, dir, `amends "picklr:/Config.pkl"
import "picklr:/null/Resource.pkl" as Null

local settings = new Null.Data { name = "settings"; values { ["app.io/tier"] = "web"; ["region"] = "eu" } }
local base = new Null.Resource { name = "base"; triggers { ["zone"] = "eu-1a" } }
data { settings }
resources {
  base
  new Null.Resource {
    name = "user"
    triggers {
      ["region"] = settings.output("values.region")
      ["tier"] = settings.output("values[\"app.io/tier\"]")
      ["zone"] = base.output("triggers.zone")
    }
  }
}
outputs { ["zone"] = base.output("triggers.zone") }
`)
	out := mustRun(t, dir, "plan")
	assert.Contains(t, out, `"region":"eu"`)
	assert.Contains(t, out, `"tier":"web"`)
	mustRun(t, dir, "apply", "--auto-approve")
	out = mustRun(t, dir, "state", "show", "null_resource.user")
	assert.Contains(t, out, "eu-1a")
	out = mustRun(t, dir, "output", "zone")
	assert.Contains(t, out, "eu-1a")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	writeConfig(t, dir, `amends "picklr:/Config.pkl"
import "picklr:/null/Resource.pkl" as Null

local base = new Null.Resource { name = "base"; triggers { ["zone"] = "eu-1a" } }
resources {
  base
  new Null.Resource { name = "user"; triggers { ["zone"] = base.output("triggers.nope") } }
}
`)
	out, err := run(t, dir, "plan")
	require.Error(t, err)
	assert.Contains(t, out, `null_resource.base has no attribute "triggers.nope"`)
}
