package e2e

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestValidateJSON checks validate's JSON output and the checks validate
// shares with plan.
func TestValidateJSON(t *testing.T) {
	dir := t.TempDir()
	type result struct {
		Valid       bool   `json:"valid"`
		Resources   int    `json:"resources"`
		DataSources int    `json:"data_sources"`
		Outputs     int    `json:"outputs"`
		Error       string `json:"error"`
	}
	validate := func(cfg string) (result, error) {
		writeConfig(t, dir, cfg)
		out, err := run(t, dir, "validate", "--json")
		var r result
		require.NoError(t, json.Unmarshal([]byte(out), &r), out)
		return r, err
	}

	r, err := validate(`amends "picklr:/Config.pkl"
import "picklr:/null/Resource.pkl" as Null

resources { new Null.Resource { name = "a" }; new Null.Resource { name = "b"; dependsOn { "null_resource.a" } } }
data { new Null.Data { name = "d" } }
outputs { ["x"] = "y" }
`)
	require.NoError(t, err)
	assert.Equal(t, result{Valid: true, Resources: 2, DataSources: 1, Outputs: 1}, r)

	// A duplicate address passes Pkl but not the plan's checks.
	r, err = validate(`amends "picklr:/Config.pkl"
import "picklr:/null/Resource.pkl" as Null

resources { new Null.Resource { name = "a" }; new Null.Resource { name = "a" } }
`)
	require.Error(t, err)
	assert.False(t, r.Valid)
	assert.Contains(t, r.Error, "null_resource.a")
	out, err := run(t, dir, "validate")
	require.Error(t, err)
	assert.Contains(t, out, "validation failed")

	// So does a cycle.
	r, err = validate(`amends "picklr:/Config.pkl"
import "picklr:/null/Resource.pkl" as Null

resources {
  new Null.Resource { name = "a"; dependsOn { "null_resource.b" } }
  new Null.Resource { name = "b"; dependsOn { "null_resource.a" } }
}
`)
	require.Error(t, err)
	assert.Contains(t, r.Error, "cycle")

	// A Pkl error is reported too.
	r, err = validate(`amends "picklr:/Config.pkl"
resources { nope }
`)
	require.Error(t, err)
	assert.False(t, r.Valid)
	assert.NotEmpty(t, r.Error)
}
