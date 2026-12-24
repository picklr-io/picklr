package e2e

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// plan --markdown prints only the plan, as Markdown for a pull request.
func TestPlanMarkdown(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(nullConfig, "1"))
	mustRun(t, dir, "init")

	out := mustRun(t, dir, "plan", "--markdown")
	assert.NotContains(t, out, "Loading configuration", "no progress messages")
	assert.Contains(t, out, "### Picklr plan: 2 to add, 0 to change, 0 to replace, 0 to destroy\n")
	assert.Contains(t, out, "| 2 | 0 | 0 | 0 | 0 |")
	assert.Contains(t, out, "<details><summary><code>+ null_resource.db</code> will be created</summary>")
	assert.Contains(t, out, "```diff\n")
	assert.Contains(t, out, `+ triggers = {"version":"1"}`)
	assert.Contains(t, out, "#### Outputs")

	mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, mustRun(t, dir, "plan", "--markdown"), "### Picklr plan: no changes")

	writeConfig(t, dir, fmt.Sprintf(nullConfig, "2"))
	out = mustRun(t, dir, "plan", "--markdown")
	assert.Contains(t, out, "<code>-/+ null_resource.db</code> will be replaced")
	assert.Contains(t, out, `! triggers = {"version":"1"} -> {"version":"2"}`)

	_, err := run(t, dir, "plan", "--markdown", "--json")
	require.Error(t, err)
}
