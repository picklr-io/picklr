package e2e

import (
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const randomPetConfig = `amends "picklr:/Config.pkl"
import "picklr:/random/Random.pkl"

resources {
  new Random.RandomPet { name = "cluster"; length = @LEN@; prefix = "dev" }
}

outputs { ["name"] = "ptr://random_pet/cluster/result" }
`

// TestRandomPet generates a readable name once and a new one when the
// length changes.
func TestRandomPet(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, strings.Replace(randomPetConfig, "@LEN@", "3", 1))
	out, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	name := mustRun(t, dir, "output", "--raw", "name")
	assert.Regexp(t, regexp.MustCompile(`^dev-[a-z]+-[a-z]+-[a-z]+$`), name)
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes", out)

	writeConfig(t, dir, strings.Replace(randomPetConfig, "@LEN@", "2", 1))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "random_pet.cluster will be replaced", out)
	out, err = run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	assert.Regexp(t, regexp.MustCompile(`^dev-[a-z]+-[a-z]+$`), mustRun(t, dir, "output", "--raw", "name"))
}
