package e2e

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// sensitiveConfig declares a resource whose triggers hold a secret, %s
// being its extra settings.
func sensitiveConfig(secret, extra string) string {
	return `amends "picklr:/Config.pkl"
import "picklr:/null/Resource.pkl" as Null

resources {
  new Null.Resource {
    name = "db"
    triggers { ["password"] = "` + secret + `" }
    ` + extra + `
  }
}
`
}

// TestSensitiveProperties checks that sensitive property values are masked
// in plans, plan JSON and state commands, while state and saved plans keep
// them, and that state keeps them masked after the configuration stops
// declaring them.
func TestSensitiveProperties(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	sensitive := `sensitiveProperties { "triggers" }`
	writeConfig(t, dir, sensitiveConfig("hunter2", sensitive))

	for _, args := range [][]string{{"plan"}, {"plan", "--json"}} {
		out := mustRun(t, dir, args...)
		assert.NotContains(t, out, "hunter2", args)
		assert.Contains(t, out, "(sensitive value)", args)
	}
	mustRun(t, dir, "plan", "-o", "saved.json")
	saved, err := os.ReadFile(filepath.Join(dir, "saved.json"))
	require.NoError(t, err)
	assert.Contains(t, string(saved), "hunter2", "a saved plan keeps the value apply needs")

	out := mustRun(t, dir, "apply", "--auto-approve", "saved.json")
	assert.NotContains(t, out, "hunter2")
	raw, err := os.ReadFile(filepath.Join(dir, ".picklr", "state.pkl"))
	require.NoError(t, err)
	assert.Contains(t, string(raw), "hunter2", "state records the real value")

	for _, args := range [][]string{{"state", "show", "null_resource.db"}, {"show"}, {"show", "--json"}} {
		out := mustRun(t, dir, args...)
		assert.NotContains(t, out, "hunter2", args)
		assert.Contains(t, out, "(sensitive value)", args)
	}

	// State remembers the property is sensitive, so changing it after the
	// configuration stops saying so still masks the old value.
	writeConfig(t, dir, sensitiveConfig("hunter3", ""))
	out = mustRun(t, dir, "plan")
	assert.NotContains(t, out, "hunter2")
	assert.NotContains(t, out, "hunter3")
	assert.Contains(t, out, "(sensitive value)")
	mustRun(t, dir, "apply", "--auto-approve")
	out = mustRun(t, dir, "state", "show", "null_resource.db")
	assert.Contains(t, out, "hunter3", "no longer sensitive once applied")

	// A destroy plan masks what state recorded.
	writeConfig(t, dir, sensitiveConfig("hunter4", sensitive))
	mustRun(t, dir, "apply", "--auto-approve")
	writeConfig(t, dir, `amends "picklr:/Config.pkl"`+"\n")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "will be destroyed")
	assert.NotContains(t, out, "hunter4")
}

// TestSensitiveOutputs checks that sensitive outputs are masked after apply
// and by picklr output, except when one is asked for by name.
func TestSensitiveOutputs(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	cfg := `amends "picklr:/Config.pkl"
import "picklr:/null/Resource.pkl" as Null

resources {
  new Null.Resource { name = "db"; triggers { ["v"] = "1" } }
}
outputs {
  ["db_id"] = "ptr://null_resource/db/id"
  ["token"] = "token-value-1"
}
%s
`
	writeConfig(t, dir, fmt.Sprintf(cfg, `sensitiveOutputs { "token" }`))

	out := mustRun(t, dir, "plan", "--json")
	assert.NotContains(t, out, "token-value-1")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.NotContains(t, out, "token-value-1")
	assert.Contains(t, out, "token = \"(sensitive value)\"")
	assert.Contains(t, out, "db_id = \"null-db\"", "other outputs still print")
	out = mustRun(t, dir, "apply", "--auto-approve", "--json")
	assert.NotContains(t, out, "token-value-1")

	for _, args := range [][]string{{"output"}, {"output", "--json"}, {"show"}, {"show", "--json"}} {
		out := mustRun(t, dir, args...)
		assert.NotContains(t, out, "token-value-1", args)
		assert.Contains(t, out, "(sensitive value)", args)
	}
	out = mustRun(t, dir, "output", "token")
	assert.Equal(t, "token-value-1", strings.TrimSpace(out), "asked for by name, it prints")
	out = mustRun(t, dir, "output", "token", "--json")
	assert.Equal(t, `"token-value-1"`, strings.TrimSpace(out))

	// Naming an output that doesn't exist is an error.
	writeConfig(t, dir, fmt.Sprintf(cfg, `sensitiveOutputs { "tokn" }`))
	out, err := run(t, dir, "plan")
	require.Error(t, err)
	assert.Contains(t, out, `sensitiveOutputs names "tokn"`)
}

// TestStateJSON checks state list and show --json, with sensitive values
// masked.
func TestStateJSON(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	out := mustRun(t, dir, "state", "list", "--json")
	assert.JSONEq(t, `[]`, out)

	writeConfig(t, dir, `amends "picklr:/Config.pkl"
import "picklr:/null/Resource.pkl" as Null

resources {
  new Null.Resource { name = "db"; triggers { ["password"] = "hunter9" }; sensitiveProperties { "triggers" } }
  new Null.Resource { name = "app"; triggers { ["db"] = "ptr://null_resource/db/id" } }
}
`)
	mustRun(t, dir, "apply", "--auto-approve")

	out = mustRun(t, dir, "state", "list", "--json")
	var list []map[string]any
	require.NoError(t, json.Unmarshal([]byte(out), &list))
	require.Len(t, list, 2)
	addrs := []any{list[0]["address"], list[1]["address"]}
	assert.ElementsMatch(t, []any{"null_resource.db", "null_resource.app"}, addrs)
	assert.Equal(t, "null", list[0]["provider"])

	out = mustRun(t, dir, "state", "show", "null_resource.app", "--json")
	var app map[string]any
	require.NoError(t, json.Unmarshal([]byte(out), &app))
	assert.Equal(t, "null_resource.app", app["address"])
	assert.Equal(t, []any{"null_resource.db"}, app["dependencies"])
	assert.Equal(t, "null-app", app["outputs"].(map[string]any)["id"])
	assert.Equal(t, map[string]any{"db": "ptr://null_resource/db/id"}, app["inputs"].(map[string]any)["triggers"])

	out = mustRun(t, dir, "state", "show", "null_resource.db", "--json")
	assert.NotContains(t, out, "hunter9")
	assert.Contains(t, out, "(sensitive value)")

	_, err := run(t, dir, "state", "show", "null_resource.nope", "--json")
	assert.Error(t, err)
}
