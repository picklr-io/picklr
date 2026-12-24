package e2e

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestApplySavedPlanWithoutPrompt checks that a saved plan applies without
// asking again, while a fresh apply still asks.
func TestApplySavedPlanWithoutPrompt(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	writeConfig(t, dir, `amends "picklr:/Config.pkl"
import "picklr:/null/Resource.pkl" as Null

resources { new Null.Resource { name = "app" } }
`)
	// No answer on stdin: a fresh apply is cancelled.
	out := mustRun(t, dir, "apply")
	assert.Contains(t, out, "Do you want to perform these actions?")
	assert.Contains(t, out, "Apply cancelled.")

	planFile := filepath.Join(dir, "plan.json")
	mustRun(t, dir, "plan", "-o", planFile)
	out = mustRun(t, dir, "apply", planFile)
	assert.NotContains(t, out, "Do you want to perform these actions?")
	assert.Contains(t, out, "null_resource.app: Creation complete")
	assert.Contains(t, mustRun(t, dir, "state", "list"), "null_resource.app")

	// The same plan again is stale and refused.
	_, err := run(t, dir, "apply", planFile)
	assert.Error(t, err)
}
