package e2e

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestPlanOutputChanges checks that plans list added, changed and removed
// outputs, known after apply for new resources and masked when sensitive,
// and that an output-only change is a change apply makes.
func TestPlanOutputChanges(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	cfg := `amends "picklr:/Config.pkl"
import "picklr:/null/Resource.pkl" as Null

resources { new Null.Resource { name = "db"; triggers { ["v"] = "1" } } }
%s
`
	writeConfig(t, dir, fmt.Sprintf(cfg, `outputs {
  ["db"] = "ptr://null_resource/db/id"
  ["url"] = "https://v1.example.com"
  ["token"] = "secret-1"
}
sensitiveOutputs { "token" }`))
	out := mustRun(t, dir, "plan")
	assert.Contains(t, out, "Changes to Outputs:")
	assert.Contains(t, out, "+ db = (known after apply)")
	assert.Contains(t, out, `+ url = "https://v1.example.com"`)
	assert.Contains(t, out, "+ token = (sensitive value)")
	assert.NotContains(t, out, "secret-1")
	mustRun(t, dir, "apply", "--auto-approve")

	// Only outputs change: the plan has changes and apply makes them.
	writeConfig(t, dir, fmt.Sprintf(cfg, `outputs {
  ["db"] = "ptr://null_resource/db/id"
  ["url"] = "https://v2.example.com"
}`))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, `~ url = "https://v1.example.com" -> "https://v2.example.com"`)
	assert.Contains(t, out, "- token = (sensitive value)", "state remembers it was sensitive")
	assert.NotContains(t, out, "db =", "an unchanged output isn't listed")
	_, code := exitCode(t, dir, "plan", "--detailed-exitcode")
	assert.Equal(t, 2, code)
	mustRun(t, dir, "apply", "--auto-approve")
	out = mustRun(t, dir, "output")
	assert.Contains(t, out, "v2.example.com")
	assert.NotContains(t, out, "token")

	// Removing every output clears them.
	writeConfig(t, dir, fmt.Sprintf(cfg, ""))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, `- url = "https://v2.example.com"`)
	mustRun(t, dir, "apply", "--auto-approve")
	out = mustRun(t, dir, "output")
	assert.Contains(t, out, "No outputs")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")
}
