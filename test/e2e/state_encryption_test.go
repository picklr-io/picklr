package e2e

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// legacyEncrypt writes content in the v1 format picklr used before v0.58.
func legacyEncrypt(t *testing.T, content, passphrase string) []byte {
	t.Helper()
	key := make([]byte, 32)
	copy(key, passphrase)
	block, err := aes.NewCipher(key)
	require.NoError(t, err)
	gcm, err := cipher.NewGCM(block)
	require.NoError(t, err)
	nonce := make([]byte, gcm.NonceSize())
	return []byte("# PICKLR_ENCRYPTED_STATE\n" + base64.StdEncoding.EncodeToString(gcm.Seal(nonce, nonce, []byte(content), nil)) + "\n")
}

// TestStateEncryptionReport checks that state encryption reports each
// file's format and whether the key opens it, and that --check enforces it.
func TestStateEncryptionReport(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	writeConfig(t, dir, fmt.Sprintf(nullConfig, "v1"))
	mustRun(t, dir, "apply", "--auto-approve")
	writeConfig(t, dir, fmt.Sprintf(nullConfig, "v2"))
	mustRun(t, dir, "apply", "--auto-approve")

	report := func(env []string) (map[string]any, error) {
		out, err := runStdoutEnv(t, dir, env, "state", "encryption", "--json", "--check")
		var r map[string]any
		require.NoError(t, json.Unmarshal([]byte(out), &r), out)
		return r, err
	}
	formats := func(r map[string]any) map[string]string {
		m := map[string]string{}
		for _, f := range r["files"].([]any) {
			f := f.(map[string]any)
			m[f["file"].(string)] = f["format"].(string)
		}
		return m
	}

	// Plain text with no key is fine.
	r, err := report(nil)
	require.NoError(t, err)
	assert.Equal(t, false, r["key_set"])
	assert.Equal(t, "plain", formats(r)["state"])
	assert.Len(t, r["files"], 2, "state and one backup")

	// With a key set, plain files fail the check.
	key := []string{"PICKLR_STATE_ENCRYPTION_KEY=key-a"}
	r, err = report(key)
	require.Error(t, err)
	assert.Equal(t, false, r["ok"])

	out, err := runEnv(t, dir, key, "state", "rekey", "--auto-approve")
	require.NoError(t, err, out)
	r, err = report(key)
	require.NoError(t, err)
	for file, format := range formats(r) {
		assert.Equal(t, "v2", format, file)
	}

	// A legacy v1 backup opens but fails the check; the wrong key fails too.
	backup := filepath.Join(dir, ".picklr", "backups", "default", "state-99.pkl")
	require.NoError(t, os.WriteFile(backup, legacyEncrypt(t, "version = 1\n", "key-a"), 0o600))
	r, err = report(key)
	require.Error(t, err)
	assert.Equal(t, "v1", formats(r)["backup 99"])
	r, err = report([]string{"PICKLR_STATE_ENCRYPTION_KEY=nope"})
	require.Error(t, err)
	for _, f := range r["files"].([]any) {
		assert.Equal(t, false, f.(map[string]any)["opens"])
	}

	// Text output names the problem.
	out, err = runEnv(t, dir, key, "state", "encryption")
	require.NoError(t, err, out)
	assert.Contains(t, out, "legacy v1 format")
	assert.Contains(t, out, "picklr state rekey")
}

// runStdoutEnv runs picklr with extra environment and returns its stdout
// alone.
func runStdoutEnv(t *testing.T, dir string, env []string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command(picklrBin, append([]string{"--no-color"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	err := cmd.Run()
	return stdout.String(), err
}
