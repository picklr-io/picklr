package e2e

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestEncryptedSavedPlan checks that plan -o encrypts the plan when state
// encryption is on, and that show, policy-check and apply read it with the
// key and refuse it clearly without.
func TestEncryptedSavedPlan(t *testing.T) {
	dir := t.TempDir()
	key := []string{"PICKLR_STATE_ENCRYPTION_KEY=0123456789abcdef0123456789abcdef"}
	_, err := runEnv(t, dir, key, "init")
	require.NoError(t, err)
	writeConfig(t, dir, fmt.Sprintf(nullConfig, "s3cr3t-trigger"))

	out, err := runEnv(t, dir, key, "plan", "-o", "plan.json")
	require.NoError(t, err, out)
	data, err := os.ReadFile(filepath.Join(dir, "plan.json"))
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(string(data), "# PICKLR_ENCRYPTED_STATE"), string(data))
	assert.NotContains(t, string(data), "s3cr3t-trigger")

	out, err = runEnv(t, dir, key, "show", "plan.json")
	require.NoError(t, err, out)
	assert.Contains(t, out, "null_resource.db")
	out, err = runEnv(t, dir, key, "show", "plan.json", "--json")
	require.NoError(t, err, out)
	assert.Contains(t, out, `"format_version": "1.2"`)

	for _, args := range [][]string{{"show", "plan.json"}, {"apply", "plan.json"}, {"policy-check", "plan.json"}} {
		out, err := runEnv(t, dir, []string{"PICKLR_STATE_ENCRYPTION_KEY="}, args...)
		require.Error(t, err, "%v without the key", args)
		assert.Contains(t, out, "saved plan plan.json is encrypted: set PICKLR_STATE_ENCRYPTION_KEY", args)
	}
	out, err = runEnv(t, dir, []string{"PICKLR_STATE_ENCRYPTION_KEY=wrong-key-wrong-key-wrong-key-xx"}, "apply", "plan.json")
	require.Error(t, err)
	assert.Contains(t, out, "wrong key")

	out, err = runEnv(t, dir, key, "apply", "plan.json")
	require.NoError(t, err, out)
	assert.Contains(t, out, "Apply complete")

	// Without a key, plans stay plain JSON.
	plain := t.TempDir()
	mustRun(t, plain, "init")
	writeConfig(t, plain, fmt.Sprintf(nullConfig, "1"))
	mustRun(t, plain, "plan", "-o", "plan.json")
	data, err = os.ReadFile(filepath.Join(plain, "plan.json"))
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(string(data), "{"))
}
