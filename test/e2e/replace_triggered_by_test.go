package e2e

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestReplaceTriggeredBy checks that a resource is replaced when a resource
// its replaceTriggeredBy names changes, and only then.
func TestReplaceTriggeredBy(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	cfg := `amends "picklr:/Config.pkl"
import "picklr:/null/Resource.pkl" as Null

local config = new Null.Resource { name = "config"; triggers { ["v"] = "%s" } }
resources {
  config
  new Null.Resource { name = "other"; triggers { ["v"] = "%s" } }
  new Null.Resource {
    name = "by_address"
    lifecycle { replaceTriggeredBy { "null_resource.config" } }
  }
  new Null.Resource {
    name = "by_reference"
    lifecycle { replaceTriggeredBy { config.output("id") } }
  }
  new Null.Resource {
    name = "chained"
    lifecycle { replaceTriggeredBy { "null_resource.by_address" } }
  }
}
`
	writeConfig(t, dir, fmt.Sprintf(cfg, "1", "1"))
	mustRun(t, dir, "apply", "--auto-approve")

	// An unrelated change replaces nothing else.
	writeConfig(t, dir, fmt.Sprintf(cfg, "1", "2"))
	out := mustRun(t, dir, "plan")
	assert.NotContains(t, out, "replaceTriggeredBy")
	mustRun(t, dir, "apply", "--auto-approve")

	// Changing the trigger replaces both dependents, and the chain.
	writeConfig(t, dir, fmt.Sprintf(cfg, "2", "2"))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "null_resource.by_address will be replaced, because null_resource.config changes (replaceTriggeredBy)")
	assert.Contains(t, out, "null_resource.by_reference will be replaced, because null_resource.config changes")
	assert.Contains(t, out, "null_resource.chained will be replaced, because null_resource.by_address changes")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "Resources: 4 added, 0 changed, 4 destroyed")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// A trigger that isn't in the configuration is an error.
	writeConfig(t, dir, `amends "picklr:/Config.pkl"
import "picklr:/null/Resource.pkl" as Null

resources {
  new Null.Resource { name = "a"; lifecycle { replaceTriggeredBy { "null_resource.missing" } } }
}
`)
	out, err := run(t, dir, "plan")
	require.Error(t, err)
	assert.Contains(t, out, `null_resource.a: replaceTriggeredBy "null_resource.missing": no such resource in the configuration`)
}
