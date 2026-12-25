package e2e

import (
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestTLSCertificateData reads a certificate made in the same apply (a
// deferred read) and a bundle from a file, and exposes their details.
func TestTLSCertificateData(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, `amends "picklr:/Config.pkl"
import "picklr:/tls/Tls.pkl"

resources {
  new Tls.PrivateKey { name = "ca"; algorithm = "ECDSA" }
  new Tls.SelfSignedCert {
    name = "ca"
    privateKeyPem = "ptr://tls_private_key/ca/private_key_pem"
    subject { commonName = "Picklr Test CA" }
    validityPeriodHours = 24
    allowedUses { "cert_signing" }
    isCaCertificate = true
  }
}

local made = new Tls.CertificateInfo { name = "made"; content = "ptr://tls_self_signed_cert/ca/cert_pem" }
data { made }
outputs {
  ["pem"] = "ptr://tls_self_signed_cert/ca/cert_pem"
  ["subject"] = made.output("certificates[0].subject")
  ["is_ca"] = made.output("certificates[0].is_ca")
  ["sha256"] = made.output("certificates[0].sha256_fingerprint")
}
`)
	out, err := run(t, dir, "plan")
	require.NoError(t, err, out)
	out, err = run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	assert.Equal(t, "CN=Picklr Test CA", mustRun(t, dir, "output", "--raw", "subject"))
	assert.Equal(t, "true", mustRun(t, dir, "output", "--raw", "is_ca"))

	pemText := mustRun(t, dir, "output", "--raw", "pem")
	block, _ := pem.Decode([]byte(pemText))
	require.NotNil(t, block, pemText)
	cert, err := x509.ParseCertificate(block.Bytes)
	require.NoError(t, err)
	sum := sha256.Sum256(cert.Raw)
	assert.Equal(t, hex.EncodeToString(sum[:]), mustRun(t, dir, "output", "--raw", "sha256"))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes", out)

	other := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(other, "bundle.pem"), []byte(pemText+pemText), 0o644))
	writeConfig(t, other, `amends "picklr:/Config.pkl"
import "picklr:/tls/Tls.pkl"

local bundle = new Tls.CertificateInfo { name = "bundle"; content = read("bundle.pem").text }
data { bundle }
outputs { ["second_not_after"] = bundle.output("certificates[1].not_after") }
`)
	out, err = run(t, other, "apply", "--auto-approve")
	require.NoError(t, err, out)
	assert.Equal(t, cert.NotAfter.UTC().Format("2006-01-02T15:04:05Z07:00"), strings.TrimSpace(mustRun(t, other, "output", "--raw", "second_not_after")))
}
