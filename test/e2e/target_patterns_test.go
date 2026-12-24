package e2e

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestTargetPatterns checks that --target takes resource types and glob
// patterns, and that a target matching nothing is an error.
func TestTargetPatterns(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	writeConfig(t, dir, `amends "picklr:/Config.pkl"
import "picklr:/null/Resource.pkl" as Null

resources {
  new Null.Resource { name = "web-1" }
  new Null.Resource { name = "web-2" }
  new Null.Resource { name = "api" }
}
`)
	out := mustRun(t, dir, "apply", "--auto-approve", "--target", "null_resource.web-*")
	assert.Contains(t, out, "null_resource.web-1")
	assert.Contains(t, out, "null_resource.web-2")
	assert.NotContains(t, out, "null_resource.api")
	state := mustRun(t, dir, "state", "list")
	assert.Contains(t, state, "Total: 2 resource(s)")

	// A type selects every resource of it.
	out = mustRun(t, dir, "plan", "--target", "null_resource")
	assert.Contains(t, out, "null_resource.api will be created")

	// Patterns match state too: destroy the web resources only.
	out = mustRun(t, dir, "destroy", "--auto-approve", "--target", "*.web-?")
	assert.Contains(t, out, "null_resource.web-1")
	assert.Contains(t, out, "null_resource.web-2")
	assert.Contains(t, mustRun(t, dir, "state", "list"), "No resources in state.")

	for _, bad := range []string{"null_resource.nope", "nothing.*", "aws:S3.Bucket"} {
		out, err := run(t, dir, "plan", "--target", bad)
		require.Error(t, err, bad)
		assert.Contains(t, out, `target "`+bad+`" matches no resource in the configuration or state`)
	}
}
