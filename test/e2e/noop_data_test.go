package e2e

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestNoOpApplyRecordsDataReads checks that apply records what data
// sources read even when no resource or output changes.
func TestNoOpApplyRecordsDataReads(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	cfg := `amends "picklr:/Config.pkl"
import "picklr:/null/Resource.pkl" as Null

resources { new Null.Resource { name = "app" } }
data { %s }
`
	writeConfig(t, dir, fmt.Sprintf(cfg, ""))
	mustRun(t, dir, "apply", "--auto-approve")

	// A new data source nothing uses yet.
	writeConfig(t, dir, fmt.Sprintf(cfg, `new Null.Data { name = "lookup"; values { ["v"] = "1" } }`))
	out := mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "Recorded what 1 data source(s) read: null_data.lookup")
	assert.Contains(t, out, "No changes")
	assert.Contains(t, mustRun(t, dir, "state", "show", "null_data.lookup"), `"v":"1"`)

	// The same read again records nothing.
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.NotContains(t, out, "Recorded what")

	// A changed read.
	writeConfig(t, dir, fmt.Sprintf(cfg, `new Null.Data { name = "lookup"; values { ["v"] = "2" } }`))
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "Recorded what 1 data source(s) read")
	assert.Contains(t, mustRun(t, dir, "state", "show", "null_data.lookup"), `"v":"2"`)

	// A removed data source leaves state.
	writeConfig(t, dir, fmt.Sprintf(cfg, ""))
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "Recorded what 1 data source(s) read: null_data.lookup")
	assert.NotContains(t, mustRun(t, dir, "state", "list"), "null_data.lookup")
}
