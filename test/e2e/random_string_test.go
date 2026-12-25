package e2e

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const randomStringConfig = `amends "picklr:/Config.pkl"
import "picklr:/random/Random.pkl"
import "picklr:/local/File.pkl"

resources {
  new Random.RandomString {
    name = "suffix"
    length = 10
    upper = false
    special = false
    minNumeric = 2
    triggers { ["env"] = "@ENV@" }
  }
  new File.File {
    name = "name"
    path = "name.txt"
    content = "ptr://random_string/suffix/result"
  }
}
`

// TestRandomString generates a string once, keeps it across plans, and
// generates a new one when a trigger changes.
func TestRandomString(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, strings.ReplaceAll(randomStringConfig, "@ENV@", "dev"))
	out := mustRun(t, dir, "plan")
	assert.Contains(t, out, "random_string.suffix will be created", out)
	out, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	first := readName(t, dir)
	assert.Regexp(t, regexp.MustCompile(`^[a-z0-9]{10}$`), first)

	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes", out)

	writeConfig(t, dir, strings.ReplaceAll(randomStringConfig, "@ENV@", "prod"))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "random_string.suffix will be replaced", out)
	out, err = run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	second := readName(t, dir)
	assert.Regexp(t, regexp.MustCompile(`^[a-z0-9]{10}$`), second)
	assert.NotEqual(t, first, second)

	out, err = run(t, dir, "destroy", "--auto-approve")
	require.NoError(t, err, out)
}

func readName(t *testing.T, dir string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "name.txt"))
	require.NoError(t, err)
	return string(b)
}
