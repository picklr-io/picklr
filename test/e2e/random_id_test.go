package e2e

import (
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const randomIDConfig = `amends "picklr:/Config.pkl"
import "picklr:/random/Random.pkl"

resources {
  new Random.RandomId { name = "app"; byteLength = 4; prefix = "app-" }
  new Random.RandomInteger { name = "port"; min = 20000; max = 29999 }
}

outputs {
  ["id"] = "ptr://random_id/app/hex"
  ["dec"] = "ptr://random_id/app/dec"
  ["port"] = "ptr://random_integer/port/result"
}
`

// TestRandomIDAndInteger checks the generated attributes and that they
// stay the same, and that changing a setting generates a new value.
func TestRandomIDAndInteger(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, randomIDConfig)
	out, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	id := mustRun(t, dir, "output", "--raw", "id")
	assert.Regexp(t, regexp.MustCompile(`^app-[0-9a-f]{8}$`), id)
	assert.Regexp(t, regexp.MustCompile(`^app-[0-9]+$`), mustRun(t, dir, "output", "--raw", "dec"))
	port, err := strconv.Atoi(strings.TrimSpace(mustRun(t, dir, "output", "--raw", "port")))
	require.NoError(t, err)
	assert.True(t, port >= 20000 && port <= 29999, port)

	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes", out)

	writeConfig(t, dir, strings.Replace(randomIDConfig, "byteLength = 4", "byteLength = 6", 1))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "random_id.app will be replaced", out)
	assert.NotContains(t, out, "random_integer.port will be", out)
	out, err = run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	assert.Regexp(t, regexp.MustCompile(`^app-[0-9a-f]{12}$`), mustRun(t, dir, "output", "--raw", "id"))

	out, err = run(t, dir, "destroy", "--auto-approve")
	require.NoError(t, err, out)
}
