package e2e

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestExternalJSON uses a nested value from a program printing any JSON.
func TestExternalJSON(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "subnets.sh"),
		[]byte("#!/bin/sh\ncat >/dev/null\necho '{\"subnets\":[{\"id\":\"subnet-1\"},{\"id\":\"subnet-2\"}],\"count\":2}'\n"), 0o755))
	writeConfig(t, dir, `amends "picklr:/Config.pkl"
import "picklr:/external/External.pkl"

local subnets = new External.Program { name = "subnets"; program { "./subnets.sh" }; resultFormat = "json" }
data { subnets }
outputs {
  ["second"] = subnets.output("result_json.subnets[1].id")
  ["count"] = subnets.output("result_json.count")
}
`)
	out, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	assert.Equal(t, "subnet-2", mustRun(t, dir, "output", "--raw", "second"))
	assert.Equal(t, "2", mustRun(t, dir, "output", "--raw", "count"))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes", out)
}
