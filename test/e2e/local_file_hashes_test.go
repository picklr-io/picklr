package e2e

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestLocalFileHashes references a written file's digest from another
// resource and an output.
func TestLocalFileHashes(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, `amends "picklr:/Config.pkl"
import "picklr:/local/File.pkl"
import "picklr:/null/Resource.pkl" as Null

resources {
  new File.File { name = "conf"; path = "app.conf"; content = "hi\n" }
  new Null.Resource { name = "app"; triggers { ["conf"] = "ptr://local_file/conf/content_md5" } }
}
outputs {
  ["md5"] = "ptr://local_file/conf/content_md5"
  ["b64"] = "ptr://local_file/conf/content_base64sha256"
}
`)
	out, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	assert.Equal(t, "764efa883dda1e11db47671c4a3bbd9e", mustRun(t, dir, "output", "--raw", "md5"))
	assert.Equal(t, "mOpuTyFvL7S2n/+bOkSELDhobKaF8/VdxIxdP7EQe+Q=", mustRun(t, dir, "output", "--raw", "b64"))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes", out)
}
