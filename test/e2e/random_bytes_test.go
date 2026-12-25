package e2e

import (
	"encoding/base64"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const randomBytesConfig = `amends "picklr:/Config.pkl"
import "picklr:/random/Random.pkl"

resources {
  new Random.RandomBytes { name = "key"; length = @LEN@ }
}

outputs { ["key"] = "ptr://random_bytes/key/base64" }
sensitiveOutputs { "key" }
`

// TestRandomBytes generates a key once, keeps it out of state output, and
// makes a new one when the length changes.
func TestRandomBytes(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, strings.Replace(randomBytesConfig, "@LEN@", "32", 1))
	out, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	key := mustRun(t, dir, "output", "--raw", "key")
	raw, err := base64.StdEncoding.DecodeString(key)
	require.NoError(t, err, key)
	assert.Len(t, raw, 32)

	out = mustRun(t, dir, "state", "show", "random_bytes.key")
	assert.NotContains(t, out, key, out)
	assert.NotContains(t, out, hex.EncodeToString(raw), out)
	assert.Contains(t, out, "(sensitive value)", out)
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes", out)

	writeConfig(t, dir, strings.Replace(randomBytesConfig, "@LEN@", "16", 1))
	out, err = run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	assert.NotContains(t, out, key, out)
	raw, err = base64.StdEncoding.DecodeString(mustRun(t, dir, "output", "--raw", "key"))
	require.NoError(t, err)
	assert.Len(t, raw, 16)
}
