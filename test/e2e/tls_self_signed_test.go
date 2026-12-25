package e2e

import (
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const tlsSelfSignedConfig = `amends "picklr:/Config.pkl"
import "picklr:/tls/Tls.pkl"
import "picklr:/local/File.pkl"

resources {
  new Tls.PrivateKey { name = "server"; algorithm = "ECDSA" }
  new Tls.SelfSignedCert {
    name = "server"
    privateKeyPem = "ptr://tls_private_key/server/private_key_pem"
    subject { commonName = "localhost"; organization = "Picklr e2e" }
    dnsNames { "localhost" }
    ipAddresses { "127.0.0.1" }
    validityPeriodHours = 24
  }
  new File.File {
    name = "cert"
    path = "server.crt"
    content = "ptr://tls_self_signed_cert/server/cert_pem"
  }
}
`

// TestTLSSelfSignedCert signs a certificate with a generated key, writes
// it, and keeps it across plans.
func TestTLSSelfSignedCert(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, tlsSelfSignedConfig)
	out, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	b, err := os.ReadFile(filepath.Join(dir, "server.crt"))
	require.NoError(t, err)
	block, _ := pem.Decode(b)
	require.NotNil(t, block, string(b))
	cert, err := x509.ParseCertificate(block.Bytes)
	require.NoError(t, err)
	assert.Equal(t, "localhost", cert.Subject.CommonName)
	assert.Equal(t, []string{"localhost"}, cert.DNSNames)
	require.NoError(t, cert.VerifyHostname("127.0.0.1"))

	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes", out)
	out, err = run(t, dir, "destroy", "--auto-approve")
	require.NoError(t, err, out)
}
