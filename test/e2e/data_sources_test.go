package e2e

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestDataSources checks that data sources are read while planning, that
// references to them resolve to what they read (so a changed result
// changes the resources and outputs using it), and that state records
// the reads.
func TestDataSources(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	cfg := `amends "picklr:/Config.pkl"
import "picklr:/null/Resource.pkl" as Null

local settings = new Null.Data { name = "settings"; values { ["version"] = "%s" } }
local base = new Null.Resource { name = "base" }
data {
  settings
  %s
}
resources {
  base
  new Null.Resource { name = "app"; triggers { ["version"] = settings.output("version") } }
  %s
}
outputs { ["version"] = settings.output("version") }
`
	writeConfig(t, dir, fmt.Sprintf(cfg, "1", "", ""))
	out := mustRun(t, dir, "plan")
	assert.Contains(t, out, `"version":"1"`)
	assert.NotContains(t, out, "ptr://null_data")
	mustRun(t, dir, "apply", "--auto-approve")
	data, err := os.ReadFile(filepath.Join(dir, ".picklr", "state.pkl"))
	require.NoError(t, err)
	assert.Contains(t, string(data), "data {")
	assert.Contains(t, string(data), `type = "null_data"`)
	out = mustRun(t, dir, "output", "version")
	assert.Contains(t, out, "1")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// A new result is a change to what uses it.
	writeConfig(t, dir, fmt.Sprintf(cfg, "2", "", ""))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "null_resource.app will be replaced")
	assert.Contains(t, out, `~ version = "1" -> "2"`)
	mustRun(t, dir, "apply", "--auto-approve")
	out = mustRun(t, dir, "output", "version")
	assert.Contains(t, out, "2")

	// A data source can read a resource already in state.
	writeConfig(t, dir, fmt.Sprintf(cfg, "2", `new Null.Data { name = "of_base"; values { ["id"] = base.output("id") } }`, ""))
	mustRun(t, dir, "plan")

	// An attribute the lookup didn't find is an error.
	writeConfig(t, dir, fmt.Sprintf(cfg, "2", "", `new Null.Resource { name = "bad"; triggers { ["x"] = settings.output("nope") } }`))
	out, err = run(t, dir, "plan")
	require.Error(t, err)
	assert.Contains(t, out, `data source null_data.settings has no attribute "nope"`)

	// A resource that doesn't exist yet can't be read at plan time.
	writeConfig(t, dir, fmt.Sprintf(cfg, "2", `new Null.Data { name = "of_new"; values { ["id"] = new_.output("id") } }`, "new_")+`local new_ = new Null.Resource { name = "new" }
`)
	out, err = run(t, dir, "plan")
	require.Error(t, err)
	assert.Contains(t, out, "data source null_data.of_new references ptr://null_resource/new/id, which doesn't exist yet")
}
