package e2e

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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
	out = mustRun(t, dir, "state", "list")
	assert.Contains(t, out, "null_data.settings (data source, provider: null)")
	assert.Contains(t, out, "Total: 2 resource(s), 1 data source(s)")
	out = mustRun(t, dir, "state", "list", "--json")
	assert.Contains(t, out, `"mode": "data"`)
	out = mustRun(t, dir, "state", "show", "null_data.settings")
	assert.Contains(t, out, "# null_data.settings (data source)")
	assert.Contains(t, out, `version = "1"`)
	out = mustRun(t, dir, "state", "show", "null_data.settings", "--json")
	assert.Contains(t, out, `"mode": "data"`)
	out = mustRun(t, dir, "refresh")
	assert.Contains(t, out, "null_data.settings: OK")
	assert.Contains(t, out, "0 data source(s) changed")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")
	out = mustRun(t, dir, "show")
	assert.Contains(t, out, "Data sources: 1")
	assert.Contains(t, out, "# null_data.settings (data source)")
	out = mustRun(t, dir, "show", "--json")
	assert.Contains(t, out, `"data": [`)
	console := exec.Command(picklrBin, "--no-color", "console")
	console.Dir = dir
	console.Stdin = strings.NewReader("state\nstate.data\ndata null_data.settings\ndata null_resource.app\nresource null_data.settings\nconfig.data\njson state.data\nexit\n")
	cout, err := console.CombinedOutput()
	require.NoError(t, err, string(cout))
	assert.Contains(t, string(cout), "Data:      1")
	assert.Contains(t, string(cout), "null_data.settings (provider: null)")
	assert.Contains(t, string(cout), `"version": "1"`)
	assert.Contains(t, string(cout), "Data source null_resource.app not found in state.")
	assert.NotContains(t, string(cout), "Resource null_data.settings not found")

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

}

// TestDataSourcesReadDuringApply checks that a data source referencing a
// resource being created is read during apply, after that resource and
// before the resources using it, which record what it found.
func TestDataSourcesReadDuringApply(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	writeConfig(t, dir, `amends "picklr:/Config.pkl"
import "picklr:/null/Resource.pkl" as Null

local base = new Null.Resource { name = "base" }
local ofBase = new Null.Data { name = "of_base"; values { ["id"] = base.output("id") } }
local chained = new Null.Data { name = "chained"; values { ["id"] = ofBase.output("id") } }
data { ofBase; chained }
resources {
  base
  new Null.Resource { name = "user"; triggers { ["id"] = chained.output("id") } }
}
outputs { ["base_id"] = ofBase.output("id") }
`)
	out := mustRun(t, dir, "plan")
	assert.Contains(t, out, "null_data.of_base will be read during apply")
	assert.Contains(t, out, `<= data "null_data" "of_base"`)
	assert.Contains(t, out, "null_data.chained will be read during apply")
	assert.Contains(t, out, "+ base_id = (known after apply)")
	mustRun(t, dir, "apply", "--auto-approve")

	out = mustRun(t, dir, "state", "show", "null_resource.user")
	assert.Contains(t, out, "null-base")
	assert.NotContains(t, out, "ptr://")
	out = mustRun(t, dir, "output", "base_id")
	assert.Contains(t, out, "null-base")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// Once the resource exists, the plan reads the data source itself.
	assert.NotContains(t, out, "read during apply")
}
