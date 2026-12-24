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

// TestJSONFormatVersion checks that every JSON object document the CLI
// prints starts with format_version, that list commands print plain arrays,
// and that show --json uses the same snake_case keys as the rest.
func TestJSONFormatVersion(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	writeConfig(t, dir, fmt.Sprintf(nullConfig, "1"))

	object := func(args ...string) map[string]any {
		t.Helper()
		out, stderr, err := runStdout(t, dir, args...)
		require.NoError(t, err, "picklr %s: %s", strings.Join(args, " "), stderr)
		require.True(t, strings.HasPrefix(out, "{\n  \"format_version\": \"1.0\""), "picklr %s doesn't start with format_version:\n%s", strings.Join(args, " "), out)
		var doc map[string]any
		require.NoError(t, json.Unmarshal([]byte(out), &doc))
		return doc
	}

	object("validate", "--json")
	object("plan", "--json", "-o", "plan.json")
	data, err := os.ReadFile(filepath.Join(dir, "plan.json"))
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(string(data), "{\n  \"format_version\": \"1.0\""), "saved plan:\n%s", data)
	object("show", "plan.json", "--json")
	object("graph", "--json")
	object("version", "--json")
	object("apply", "plan.json", "--json")
	state := object("show", "--json")
	assert.EqualValues(t, 1, state["serial"])
	resources := state["resources"].([]any)
	require.Len(t, resources, 2)
	assert.Contains(t, resources[0], "inputs_hash")
	object("state", "show", "--json", "null_resource.db")
	object("refresh", "--json")
	object("providers", "--json")
	object("workspace", "list", "--json")
	object("workspace", "show", "--json")

	// Lists stay arrays, and output --json is the outputs themselves.
	out := mustRun(t, dir, "state", "list", "--json")
	assert.True(t, strings.HasPrefix(out, "["), out)
	out = mustRun(t, dir, "output", "--json")
	assert.NotContains(t, out, "format_version")

	// The first JSON event carries the version too.
	out, stderr, err := runStdout(t, dir, "destroy", "--json-events", "--auto-approve")
	require.NoError(t, err, stderr)
	assert.Equal(t, "1.0", jsonLines(t, out)[0]["format_version"])
}
