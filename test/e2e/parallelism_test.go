package e2e

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestParallelismFlag applies and destroys one operation at a time and
// rejects a parallelism below 1.
func TestParallelismFlag(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	writeConfig(t, dir, `amends "picklr:/Config.pkl"
import "picklr:/null/Resource.pkl" as Null

resources {
  new Null.Resource { name = "a" }
  new Null.Resource { name = "b"; triggers { ["a"] = "ptr://null_resource/a/id" } }
  new Null.Resource { name = "c" }
}
`)
	for _, cmd := range []string{"apply", "destroy"} {
		out, err := run(t, dir, cmd, "--auto-approve", "--parallelism", "0")
		require.Error(t, err, cmd)
		assert.Contains(t, out, "--parallelism must be at least 1")
	}
	out := mustRun(t, dir, "apply", "--auto-approve", "--parallelism", "1")
	assert.Contains(t, out, "Apply complete")
	out = mustRun(t, dir, "state", "list")
	assert.Contains(t, out, "null_resource.b")
	mustRun(t, dir, "destroy", "--auto-approve", "--parallelism", "1")
	out = mustRun(t, dir, "state", "list")
	assert.NotContains(t, out, "null_resource")
}
