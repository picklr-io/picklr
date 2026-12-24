package e2e

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestDataSourceDependsOn checks that a data source with dependsOn on a
// resource that has changes is read during apply, after that change.
func TestDataSourceDependsOn(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	cfg := `amends "picklr:/Config.pkl"
import "picklr:/null/Resource.pkl" as Null

local seed = new Null.Resource { name = "seed"; triggers { ["v"] = "%s" } }
local after = new Null.Data { name = "after"; dependsOn { "null_resource.seed" }; values { ["v"] = "%s" } }
resources { seed }
data { after }
outputs { ["v"] = after.output("v") }
`
	writeConfig(t, dir, fmt.Sprintf(cfg, "1", "1"))
	out := mustRun(t, dir, "plan")
	assert.Contains(t, out, `null_data.after will be read during apply`)
	mustRun(t, dir, "apply", "--auto-approve")
	out = mustRun(t, dir, "output", "v")
	assert.Contains(t, out, "1")

	// Nothing changes: read at plan time, so there's nothing to do.
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// The resource is replaced: the read waits for it again.
	writeConfig(t, dir, fmt.Sprintf(cfg, "2", "2"))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "null_resource.seed will be replaced")
	assert.Contains(t, out, `null_data.after will be read during apply`)
	assert.Contains(t, out, `~ v = "1" -> (known after apply)`)
	mustRun(t, dir, "apply", "--auto-approve")
	out = mustRun(t, dir, "output", "v")
	assert.Contains(t, out, "2")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")
}
