package e2e

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestLocalSensitiveFile writes a generated key to a 0600 file without its
// content showing in plans, state output or drift.
func TestLocalSensitiveFile(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, `amends "picklr:/Config.pkl"
import "picklr:/local/File.pkl"
import "picklr:/tls/Tls.pkl"

resources {
  new Tls.PrivateKey { name = "deploy"; algorithm = "ED25519" }
  new File.SensitiveFile {
    name = "key"
    path = "keys/deploy.pem"
    content = "ptr://tls_private_key/deploy/private_key_pem"
  }
}
`)
	out, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	path := filepath.Join(dir, "keys", "deploy.pem")
	b, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Contains(t, string(b), "BEGIN PRIVATE KEY")
	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())

	out = mustRun(t, dir, "state", "show", "local_sensitive_file.key")
	assert.NotContains(t, out, "PRIVATE KEY", out)
	assert.Contains(t, out, "(sensitive value)", out)
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes", out)

	require.NoError(t, os.WriteFile(path, []byte("tampered with\n"), 0o600))
	out = mustRun(t, dir, "plan", "--refresh")
	assert.Contains(t, out, "local_sensitive_file.key will be updated in-place", out)
	assert.NotContains(t, out, "tampered", out)
	assert.NotContains(t, out, "PRIVATE KEY", out)
	out, err = run(t, dir, "apply", "--auto-approve", "--refresh")
	require.NoError(t, err, out)
	b, _ = os.ReadFile(path)
	assert.Contains(t, string(b), "BEGIN PRIVATE KEY", "restored")
}
