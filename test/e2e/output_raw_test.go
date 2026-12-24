package e2e

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestOutputRaw checks output formats for scripts.
func TestOutputRaw(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	writeConfig(t, dir, `amends "picklr:/Config.pkl"

outputs {
  ["name"] = "app"
  ["port"] = 8080
  ["on"] = true
  ["tags"] = new Mapping { ["team"] = "core"; ["nested"] = new Mapping { ["a"] = "b" } }
  ["ids"] = new Listing { "x"; "y" }
}
`)
	mustRun(t, dir, "apply", "--auto-approve")

	assert.Equal(t, "app", mustRun(t, dir, "output", "name", "--raw"))
	assert.Equal(t, "8080", mustRun(t, dir, "output", "port", "--raw"))
	assert.Equal(t, "true", mustRun(t, dir, "output", "on", "--raw"))
	assert.Equal(t, "app\n", mustRun(t, dir, "output", "name"))

	out, err := run(t, dir, "output", "tags", "--raw")
	require.Error(t, err)
	assert.Contains(t, out, "not a string, number or boolean")
	_, err = run(t, dir, "output", "--raw")
	require.Error(t, err)

	out = mustRun(t, dir, "output", "tags")
	assert.Contains(t, out, `"team": "core"`)
	assert.Contains(t, out, `"a": "b"`)
	assert.Equal(t, "[\"x\",\"y\"]\n", mustRun(t, dir, "output", "ids", "--json"))
	out = mustRun(t, dir, "output", "--json")
	assert.Contains(t, out, `"nested": {`)
}
