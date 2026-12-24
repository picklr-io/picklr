package e2e

import (
	"os"
	"path/filepath"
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
