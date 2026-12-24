package e2e

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestJSONFailedApply checks that a failed apply --json still prints a JSON
// result on stdout, saying what changed before the failure, and exits 1.
func TestJSONFailedApply(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	writeConfig(t, dir, failingConfig)

	out, stderr, err := runStdout(t, dir, "apply", "--json", "--auto-approve")
	require.Error(t, err)
	assert.Contains(t, stderr, "apply failed")
	var result struct {
		Status    string           `json:"status"`
		Error     string           `json:"error"`
		Resources int              `json:"resources"`
		Summary   map[string]int   `json:"summary"`
		Changes   []map[string]any `json:"changes"`
	}
	require.NoError(t, json.Unmarshal([]byte(out), &result), "stdout isn't one JSON document:\n%s", out)
	assert.Equal(t, "failed", result.Status)
	assert.Contains(t, result.Error, "nope")
	assert.Equal(t, 2, result.Summary["create"])
	assert.Equal(t, 1, result.Resources, "db was created before app failed")
	byAddress := map[string]map[string]any{}
	for _, c := range result.Changes {
		byAddress[c["address"].(string)] = c
	}
	assert.Equal(t, "completed", byAddress["null_resource.db"]["status"])
	assert.Equal(t, "CREATE", byAddress["null_resource.db"]["action"])
	assert.Equal(t, "failed", byAddress["null_resource.app"]["status"])
	assert.Contains(t, byAddress["null_resource.app"]["error"], "nope")

	// A run that succeeds says so.
	writeConfig(t, dir, `amends "picklr:/Config.pkl"
import "picklr:/null/Resource.pkl" as Null

resources {
  new Null.Resource { name = "db"; triggers { ["version"] = "1" } }
}
`)
	out, stderr, err = runStdout(t, dir, "apply", "--json", "--auto-approve")
	require.NoError(t, err, stderr)
	require.NoError(t, json.Unmarshal([]byte(out), &result), out)
	assert.Equal(t, "succeeded", result.Status)
}
