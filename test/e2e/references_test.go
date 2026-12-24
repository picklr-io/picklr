package e2e

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestBadReferences checks that a reference to an attribute an existing
// resource doesn't have fails the plan, naming the attributes it has, for
// resources and outputs; and that one to a resource being created is left
// for apply, which refuses to send it unresolved.
func TestBadReferences(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	cfg := `amends "picklr:/Config.pkl"
import "picklr:/null/Resource.pkl" as Null

resources {
  new Null.Resource { name = "db"; triggers { ["v"] = "1" } }
  new Null.Resource { name = "app"; triggers { ["db"] = "%s" } }
}
outputs { ["db"] = "%s" }
`
	good := "ptr://null_resource/db/id"
	bad := "ptr://null_resource/db/db_id"

	// Both resources are new: the bad reference is only caught at apply.
	writeConfig(t, dir, fmt.Sprintf(cfg, bad, good))
	mustRun(t, dir, "plan")
	out, err := run(t, dir, "apply", "--auto-approve")
	require.Error(t, err)
	assert.Contains(t, out, `reference ptr://null_resource/db/db_id didn't resolve`)
	assert.NotContains(t, out, "null_resource.app: Creation complete")

	// db exists now: the plan fails and lists its attributes.
	out, err = run(t, dir, "plan")
	require.Error(t, err)
	assert.Contains(t, out, `null_resource.app references ptr://null_resource/db/db_id, but null_resource.db has no attribute "db_id" (it has: id, triggers)`)

	writeConfig(t, dir, fmt.Sprintf(cfg, good, bad))
	out, err = run(t, dir, "plan")
	require.Error(t, err)
	assert.Contains(t, out, `output db references ptr://null_resource/db/db_id`)

	writeConfig(t, dir, fmt.Sprintf(cfg, good, good))
	mustRun(t, dir, "apply", "--auto-approve")
	out = mustRun(t, dir, "output", "db")
	assert.Contains(t, out, "null-db")
}
