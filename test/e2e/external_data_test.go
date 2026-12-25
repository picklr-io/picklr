package e2e

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestExternalData runs a program while planning and uses a value it
// prints; a failing program fails the plan with its stderr.
func TestExternalData(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "scripts"), 0o755))
	lookup := filepath.Join(dir, "scripts", "lookup.sh")
	write := func(body string) {
		require.NoError(t, os.WriteFile(lookup, []byte("#!/bin/sh\n"+body), 0o755))
	}
	// Reads the query and answers from a file next to it.
	write(`cat >/dev/null; printf '{"image":"%s"}' "$(cat image.txt)"` + "\n")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "scripts", "image.txt"), []byte("app:1"), 0o644))
	writeConfig(t, dir, `amends "picklr:/Config.pkl"
import "picklr:/external/External.pkl"
import "picklr:/null/Resource.pkl" as Null

local image = new External.Program {
  name = "image"
  program { "./lookup.sh" }
  workingDir = "scripts"
  query { ["environment"] = "dev" }
}
data { image }
resources {
  new Null.Resource { name = "app"; triggers { ["image"] = image.output("result.image") } }
}
outputs { ["image"] = image.output("result.image") }
`)
	out, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	assert.Equal(t, "app:1", mustRun(t, dir, "output", "image", "--raw"))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes", out)

	require.NoError(t, os.WriteFile(filepath.Join(dir, "scripts", "image.txt"), []byte("app:2"), 0o644))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "null_resource.app will be replaced", out)

	write("echo 'registry unreachable' >&2; exit 1\n")
	out, err = run(t, dir, "plan")
	require.Error(t, err, out)
	assert.Contains(t, out, "registry unreachable", out)
}
