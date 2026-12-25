package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestTLSPublicKeyData derives the public key of a key file made outside
// Picklr, without showing the private key in the plan. ECDSA, because
// ssh-keygen can't read PKCS#8 Ed25519 keys for the cross-check.
func TestTLSPublicKeyData(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, `amends "picklr:/Config.pkl"
import "picklr:/tls/Tls.pkl"

resources {
  new Tls.PrivateKey { name = "made"; algorithm = "ECDSA" }
}
outputs { ["pem"] = "ptr://tls_private_key/made/private_key_pem"; ["ssh"] = "ptr://tls_private_key/made/public_key_openssh" }
`)
	out, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	pem := mustRun(t, dir, "output", "--raw", "pem")
	want := strings.TrimSpace(mustRun(t, dir, "output", "--raw", "ssh"))

	other := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(other, "deploy.pem"), []byte(pem), 0o600))
	writeConfig(t, other, `amends "picklr:/Config.pkl"
import "picklr:/tls/Tls.pkl"

local key = new Tls.PublicKey { name = "deploy"; privateKeyPem = read("deploy.pem").text }
data { key }
outputs {
  ["ssh"] = key.output("public_key_openssh")
  ["algorithm"] = key.output("algorithm")
}
`)
	out, err = run(t, other, "plan")
	require.NoError(t, err, out)
	assert.NotContains(t, out, "PRIVATE KEY", out)
	out, err = run(t, other, "apply", "--auto-approve")
	require.NoError(t, err, out)
	assert.Equal(t, want, strings.TrimSpace(mustRun(t, other, "output", "--raw", "ssh")))
	assert.Equal(t, "ECDSA", mustRun(t, other, "output", "--raw", "algorithm"))

	if keygen, err := exec.LookPath("ssh-keygen"); err == nil {
		got, err := exec.Command(keygen, "-y", "-f", filepath.Join(other, "deploy.pem")).Output()
		require.NoError(t, err)
		assert.Equal(t, strings.Fields(want)[1], strings.Fields(string(got))[1])
	}
}
