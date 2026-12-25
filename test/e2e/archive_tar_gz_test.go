package e2e

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestArchiveTarGz builds a .tar.gz that tar can list, plans no changes on
// the same sources, and rebuilds when a source changes.
func TestArchiveTarGz(t *testing.T) {
	dir := t.TempDir()
	config := `amends "picklr:/Config.pkl"
import "picklr:/archive/Archive.pkl"

resources {
  new Archive.File {
    name = "site"
    type = "tar.gz"
    outputPath = "dist/site.tar.gz"
    sources { ["index.html"] = "@BODY@"; ["css/site.css"] = "body {}" }
  }
}
`
	writeConfig(t, dir, strings.Replace(config, "@BODY@", "v1", 1))
	out, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	if tarBin, err := exec.LookPath("tar"); err == nil {
		list, err := exec.Command(tarBin, "-tzf", filepath.Join(dir, "dist", "site.tar.gz")).Output()
		require.NoError(t, err)
		assert.Equal(t, "css/site.css\nindex.html\n", string(list))
	}
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes", out)

	writeConfig(t, dir, strings.Replace(config, "@BODY@", "v2", 1))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "archive_file.site will be replaced", out)
}
