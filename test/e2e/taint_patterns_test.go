package e2e

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestTaintPatterns taints and untaints several resources by pattern, with
// and without --dry-run, and refuses when any argument matches nothing.
func TestTaintPatterns(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	writeConfig(t, dir, `amends "picklr:/Config.pkl"
import "picklr:/null/Resource.pkl" as Null

resources {
  new Null.Resource { name = "web-1" }
  new Null.Resource { name = "web-2" }
  new Null.Resource { name = "db" }
}
`)
	mustRun(t, dir, "apply", "--auto-approve")

	out := mustRun(t, dir, "taint", "--dry-run", "null_resource.web-*")
	assert.Contains(t, out, "Would taint null_resource.web-1")
	assert.Contains(t, out, "Would taint null_resource.web-2")
	assert.Contains(t, out, "Dry run: state not changed.")
	assert.Contains(t, mustRun(t, dir, "plan"), "No changes")

	// One argument matching nothing changes nothing.
	_, err := run(t, dir, "taint", "null_resource.db", "null_resource.missing")
	require.Error(t, err)
	assert.Contains(t, mustRun(t, dir, "plan"), "No changes")

	out = mustRun(t, dir, "taint", "null_resource.web-*", "null_resource.db")
	assert.Contains(t, out, "Resource null_resource.web-1 has been tainted")
	assert.Contains(t, out, "Resource null_resource.db has been tainted")
	assert.Contains(t, mustRun(t, dir, "plan"), "Replace: 3")

	out = mustRun(t, dir, "untaint", "--dry-run", "null_resource")
	assert.Contains(t, out, "Would untaint null_resource.db")
	assert.Contains(t, mustRun(t, dir, "plan"), "Replace: 3")

	mustRun(t, dir, "untaint", "null_resource.web-1", "null_resource.db")
	assert.Contains(t, mustRun(t, dir, "plan"), "Replace: 1")
	mustRun(t, dir, "untaint", "null_resource")
	assert.Contains(t, mustRun(t, dir, "plan"), "No changes")
}
