package e2e

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// movedConfig names the database %[1]s, with %[2]s as extra top-level
// settings such as moved entries.
const movedConfig = `amends "picklr:/Config.pkl"
import "picklr:/null/Resource.pkl" as Null

resources {
  new Null.Resource { name = "%[1]s"; triggers { ["version"] = "1" } }
  new Null.Resource { name = "app"; triggers { ["db_id"] = "ptr://null_resource/%[1]s/id" } }
}
%[2]s
`

// TestMoved renames a resource with a moved entry: the plan moves it
// instead of replacing it, apply moves it in state (also from a saved
// plan), and the entry is then a no-op.
func TestMoved(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	cfg := func(name, extra string) string {
		return strings.NewReplacer("%[1]s", name, "%[2]s", extra).Replace(movedConfig)
	}
	writeConfig(t, dir, cfg("db", ""))
	mustRun(t, dir, "apply", "--auto-approve")
	id := func(name string) string {
		out := mustRun(t, dir, "state", "show", "null_resource."+name)
		_, after, _ := strings.Cut(out, "id = ")
		line, _, _ := strings.Cut(after, "\n")
		return line
	}
	before := id("db")
	require.NotEmpty(t, before)

	moved := `moved { new { from = "null_resource.db"; to = "null_resource.database" } }`
	writeConfig(t, dir, cfg("database", moved))
	out := mustRun(t, dir, "plan")
	assert.Contains(t, out, "# null_resource.db has moved to null_resource.database")
	assert.Contains(t, out, "Move:    1")
	assert.NotContains(t, out, "will be")
	_, code := exitCode(t, dir, "plan", "--detailed-exitcode")
	assert.Equal(t, 2, code, "a move is a change")

	mustRun(t, dir, "plan", "-o", "saved.json")
	out = mustRun(t, dir, "apply", "--auto-approve", "saved.json")
	assert.NotContains(t, out, "No changes")
	out = mustRun(t, dir, "state", "list")
	assert.Contains(t, out, "null_resource.database")
	assert.NotContains(t, out, "null_resource.db\n")
	assert.Equal(t, before, id("database"), "the same resource")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes", "the entry is a no-op once applied")

	// A move to an address the configuration doesn't have is an error.
	writeConfig(t, dir, cfg("database", `moved { new { from = "null_resource.x"; to = "null_resource.y" } }`))
	out, err := run(t, dir, "plan")
	require.Error(t, err)
	assert.Contains(t, out, "isn't in the configuration")
}

// TestRemoved stops managing a resource with a removed entry: it is
// dropped from state without being destroyed.
func TestRemoved(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	both := `amends "picklr:/Config.pkl"
import "picklr:/null/Resource.pkl" as Null

resources {
  new Null.Resource { name = "keep"; triggers { ["v"] = "1" } }
  %s
}
%s
`
	writeConfig(t, dir, fmt.Sprintf(both, `new Null.Resource { name = "legacy"; triggers { ["v"] = "1" } }`, ""))
	mustRun(t, dir, "apply", "--auto-approve")

	writeConfig(t, dir, fmt.Sprintf(both, `new Null.Resource { name = "legacy"; triggers { ["v"] = "1" } }`, `removed { "null_resource.legacy" }`))
	out, err := run(t, dir, "plan")
	require.Error(t, err)
	assert.Contains(t, out, "still in the configuration")

	writeConfig(t, dir, fmt.Sprintf(both, "", `removed { "null_resource.legacy" }`))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "# null_resource.legacy will be removed from state (it is not destroyed)")
	assert.Contains(t, out, "Forget:  1")
	assert.Contains(t, out, "Delete:  0")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.NotContains(t, out, "Destroying")
	out = mustRun(t, dir, "state", "list")
	assert.NotContains(t, out, "legacy")
	assert.Contains(t, out, "null_resource.keep")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes", "the entry is a no-op once applied")
}
