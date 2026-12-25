package e2e

import (
	"encoding/json"
	"testing"
	"unicode"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const randomPasswordConfig = `amends "picklr:/Config.pkl"
import "picklr:/random/Random.pkl"

resources {
  new Random.RandomPassword { name = "db" }
}

outputs {
  ["password"] = "ptr://random_password/db/result"
}

sensitiveOutputs { "password" }
`

// TestRandomPassword generates a password with every class, masks it in
// state output, and still prints it from output.
func TestRandomPassword(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, randomPasswordConfig)
	out, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)

	raw := mustRun(t, dir, "output", "--raw", "password")
	require.Len(t, raw, 16, raw)
	var lower, upper, digit, other bool
	for _, r := range raw {
		switch {
		case unicode.IsLower(r):
			lower = true
		case unicode.IsUpper(r):
			upper = true
		case unicode.IsDigit(r):
			digit = true
		default:
			other = true
		}
	}
	assert.True(t, lower && upper && digit && other, raw)

	out = mustRun(t, dir, "state", "show", "random_password.db")
	assert.NotContains(t, out, raw, out)
	assert.Contains(t, out, "(sensitive value)", out)
	out = mustRun(t, dir, "state", "show", "random_password.db", "--json")
	assert.NotContains(t, out, raw, out)
	var shown map[string]any
	require.NoError(t, json.Unmarshal([]byte(out), &shown))

	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes", out)
	out, err = run(t, dir, "destroy", "--auto-approve")
	require.NoError(t, err, out)
}
