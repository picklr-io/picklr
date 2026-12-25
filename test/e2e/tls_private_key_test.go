package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const tlsPrivateKeyConfig = `amends "picklr:/Config.pkl"
import "picklr:/tls/Tls.pkl"
import "picklr:/local/File.pkl"

resources {
  new Tls.PrivateKey { name = "deploy"; algorithm = "ED25519" }
  new File.File {
    name = "pub"
    path = "deploy.pub"
    content = "ptr://tls_private_key/deploy/public_key_openssh"
  }
}
`

// TestTLSPrivateKey generates a key, writes its OpenSSH public key, masks
// the private key in state output, and keeps it across plans.
func TestTLSPrivateKey(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, tlsPrivateKeyConfig)
	out, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	pub, err := os.ReadFile(filepath.Join(dir, "deploy.pub"))
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(string(pub), "ssh-ed25519 "), string(pub))

	out = mustRun(t, dir, "state", "show", "tls_private_key.deploy")
	assert.NotContains(t, out, "BEGIN PRIVATE KEY", out)
	assert.Contains(t, out, "ssh-ed25519", out)

	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes", out)
	out, err = run(t, dir, "destroy", "--auto-approve")
	require.NoError(t, err, out)
}
