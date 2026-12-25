package e2e

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestTLSLocalCA applies examples/tls-local-ca and checks that the server
// certificate chains to the CA and matches the server key.
func TestTLSLocalCA(t *testing.T) {
	dir := t.TempDir()
	example, err := filepath.Abs(filepath.Join("..", "..", "examples", "tls-local-ca", "main.pkl"))
	require.NoError(t, err)
	writeConfig(t, dir, fmt.Sprintf("amends \"file://%s\"\n", filepath.ToSlash(example)))
	out, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)

	read := func(name string) []byte {
		b, err := os.ReadFile(filepath.Join(dir, "certs", name))
		require.NoError(t, err)
		return b
	}
	pair, err := tls.X509KeyPair(read("server.crt"), read("server.key"))
	require.NoError(t, err, "certificate matches key")
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	require.NoError(t, err)
	roots := x509.NewCertPool()
	require.True(t, roots.AppendCertsFromPEM(read("ca.crt")))
	_, err = leaf.Verify(x509.VerifyOptions{DNSName: "localhost", Roots: roots})
	require.NoError(t, err)

	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes", out)
	out, err = run(t, dir, "destroy", "--auto-approve")
	require.NoError(t, err, out)
}
