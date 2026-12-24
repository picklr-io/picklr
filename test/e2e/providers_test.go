package e2e

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestProviders checks that picklr providers lists the providers the
// configuration and state use, without printing setting values.
func TestProviders(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	writeConfig(t, dir, `amends "picklr:/Config.pkl"
import "picklr:/null/Resource.pkl" as Null

resources {
  new Null.Resource { name = "a" }
  new Null.Resource { name = "b" }
}
data { new Null.Data { name = "lookup"; values { ["v"] = "1" } } }
`)
	mustRun(t, dir, "apply", "--auto-approve")

	// The configuration moves on: one null resource left, and AWS settings.
	writeConfig(t, dir, `amends "picklr:/Config.pkl"
import "picklr:/null/Resource.pkl" as Null

aws {
  region = "eu-west-1"
  accessKey = "AKIASECRETVALUE"
}
resources { new Null.Resource { name = "a" } }
`)
	out := mustRun(t, dir, "providers")
	assert.Contains(t, out, "aws\n  settings: accessKey, region\n")
	assert.NotContains(t, out, "AKIASECRETVALUE")
	assert.NotContains(t, out, "eu-west-1")
	assert.Contains(t, out, "null\n")
	assert.Contains(t, out, "  configuration: null_resource (1)\n")
	assert.Contains(t, out, "  state: null_resource (2)\n")
	assert.Contains(t, out, "  state data: null_data (1)\n")

	var doc struct {
		Providers []struct {
			Name     string   `json:"name"`
			Builtin  bool     `json:"builtin"`
			Source   string   `json:"source"`
			Settings []string `json:"settings"`
			Config   struct {
				Resources map[string]int `json:"resources"`
				Data      map[string]int `json:"data"`
			} `json:"config"`
			State struct {
				Resources map[string]int `json:"resources"`
				Data      map[string]int `json:"data"`
			} `json:"state"`
		} `json:"providers"`
	}
	out = mustRun(t, dir, "providers", "--json")
	require.NoError(t, json.Unmarshal([]byte(out), &doc), out)
	assert.NotContains(t, out, "AKIASECRETVALUE")
	require.Len(t, doc.Providers, 2)
	assert.Equal(t, "aws", doc.Providers[0].Name)
	assert.True(t, doc.Providers[0].Builtin)
	assert.Equal(t, "builtin", doc.Providers[0].Source)
	assert.Equal(t, []string{"accessKey", "region"}, doc.Providers[0].Settings)
	assert.Empty(t, doc.Providers[0].Config.Resources)
	null := doc.Providers[1]
	assert.Equal(t, "null", null.Name)
	assert.Equal(t, map[string]int{"null_resource": 1}, null.Config.Resources)
	assert.Equal(t, map[string]int{"null_resource": 2}, null.State.Resources)
	assert.Equal(t, map[string]int{"null_data": 1}, null.State.Data)

	// With no configuration it lists what state records.
	empty := t.TempDir()
	assert.Contains(t, mustRun(t, empty, "providers"), "No providers")
}
