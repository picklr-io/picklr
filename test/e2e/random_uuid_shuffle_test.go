package e2e

import (
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const randomUUIDShuffleConfig = `amends "picklr:/Config.pkl"
import "picklr:/random/Random.pkl"
import "picklr:/null/Resource.pkl" as Null

resources {
  new Random.RandomUuid { name = "key" }
  new Random.RandomShuffle {
    name = "zones"
    input { "us-east-1a"; "us-east-1b"; "us-east-1c"; "us-east-1d" }
    resultCount = 2
  }
  new Null.Resource { name = "web"; triggers { ["zone"] = "ptr://random_shuffle/zones/result[0]" } }
}

outputs {
  ["key"] = "ptr://random_uuid/key/result"
  ["zones"] = "ptr://random_shuffle/zones/result"
  ["first"] = "ptr://random_shuffle/zones/result[1]"
}
`

// TestRandomUUIDAndShuffle checks a UUID and a shuffled pick, that they
// stay the same, and that a new input shuffles again.
func TestRandomUUIDAndShuffle(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, randomUUIDShuffleConfig)
	out, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	key := mustRun(t, dir, "output", "--raw", "key")
	assert.Regexp(t, regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`), key)
	zones := mustRun(t, dir, "output", "--json", "zones")
	assert.Equal(t, 2, strings.Count(zones, "us-east-1"), zones)
	assert.Regexp(t, regexp.MustCompile(`^us-east-1[a-d]$`), mustRun(t, dir, "output", "--raw", "first"))

	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes", out)

	writeConfig(t, dir, strings.Replace(randomUUIDShuffleConfig, `; "us-east-1d"`, "", 1))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "random_shuffle.zones will be replaced", out)
	assert.NotContains(t, out, "random_uuid.key will be", out)
	out, err = run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	assert.Equal(t, key, mustRun(t, dir, "output", "--raw", "key"))
}
