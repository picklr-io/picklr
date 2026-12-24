package e2e

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestRefreshJSON checks refresh --json prints one object with every
// resource and data source read and nothing else on stdout.
func TestRefreshJSON(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")

	var empty map[string]any
	require.NoError(t, json.Unmarshal([]byte(mustRun(t, dir, "refresh", "--json")), &empty))
	assert.Empty(t, empty["resources"])

	writeConfig(t, dir, `amends "picklr:/Config.pkl"
import "picklr:/null/Resource.pkl" as Null

resources {
  new Null.Resource { name = "a" }
  new Null.Resource { name = "b" }
}
data { new Null.Data { name = "settings"; values { ["k"] = "v" } } }
`)
	mustRun(t, dir, "apply", "--auto-approve")

	out := mustRun(t, dir, "refresh", "--json")
	var report struct {
		Resources []struct {
			Address, Status string
		} `json:"resources"`
		DataSources []struct {
			Address, Status string
		} `json:"data_sources"`
		Drifted, Deleted, Failed int
		DataChanged              int  `json:"data_changed"`
		Written                  bool `json:"state_written"`
	}
	require.NoError(t, json.Unmarshal([]byte(out), &report), out)
	require.Len(t, report.Resources, 2)
	addrs := []string{report.Resources[0].Address, report.Resources[1].Address}
	assert.ElementsMatch(t, []string{"null_resource.a", "null_resource.b"}, addrs)
	assert.Equal(t, "ok", report.Resources[0].Status)
	assert.Equal(t, "ok", report.Resources[1].Status)
	require.Len(t, report.DataSources, 1)
	assert.Equal(t, "null_data.settings", report.DataSources[0].Address)
	assert.Equal(t, "ok", report.DataSources[0].Status)
	assert.Zero(t, report.Failed)
	assert.False(t, report.Written)
}
