package tls

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"testing"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCertificateData(t *testing.T) {
	p := New()
	caKey, err := applyPrivateKey([]byte(`{"algorithm":"ECDSA"}`))
	require.NoError(t, err)
	caPEM := caKey.(PrivateKeyState).PrivateKeyPEM
	ca, err := p.applySelfSigned(mustJSON(t, map[string]any{
		"privateKeyPem": caPEM, "isCaCertificate": true, "validityPeriodHours": 48,
		"subject": map[string]any{"commonName": "Test CA"}, "allowedUses": []string{"cert_signing"},
	}))
	require.NoError(t, err)
	caCert := ca.(CertState).CertPEM

	leafKey, err := applyPrivateKey([]byte(`{"algorithm":"ED25519"}`))
	require.NoError(t, err)
	csr, err := applyCertRequest(mustJSON(t, map[string]any{
		"privateKeyPem": leafKey.(PrivateKeyState).PrivateKeyPEM,
		"subject":       map[string]any{"commonName": "app"}, "dnsNames": []string{"app.internal"}, "ipAddresses": []string{"10.0.0.5"},
	}))
	require.NoError(t, err)
	leaf, err := p.applyLocallySigned(mustJSON(t, map[string]any{
		"certRequestPem": csr.(CertRequestState).CertRequestPEM, "caPrivateKeyPem": caPEM, "caCertPem": caCert,
		"validityPeriodHours": 24, "allowedUses": []string{"server_auth"},
	}))
	require.NoError(t, err)
	leafCert := leaf.(CertState).CertPEM

	chain := leafCert + "-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----\n" + caCert
	resp, err := p.ReadData(context.Background(), &pb.ReadDataRequest{Type: "tls_certificate_data", ConfigJson: mustJSON(t, map[string]any{"content": chain})})
	require.NoError(t, err)
	var out CertificateData
	require.NoError(t, json.Unmarshal(resp.StateJson, &out))
	require.Len(t, out.Certificates, 2)

	l, c := out.Certificates[0], out.Certificates[1]
	assert.Equal(t, "CN=app", l.Subject)
	assert.Equal(t, "CN=Test CA", l.Issuer)
	assert.False(t, l.IsCA)
	assert.True(t, c.IsCA)
	assert.Equal(t, []string{"app.internal"}, l.DNSNames)
	assert.Equal(t, []string{"10.0.0.5"}, l.IPAddresses)
	assert.Equal(t, "Ed25519", l.PublicKeyAlgorithm)
	assert.Equal(t, "ECDSA-SHA256", l.SignatureAlgorithm)
	assert.Equal(t, leafCert, l.CertPEM)

	block, _ := pem.Decode([]byte(leafCert))
	cert, err := x509.ParseCertificate(block.Bytes)
	require.NoError(t, err)
	sum := sha256.Sum256(cert.Raw)
	assert.Equal(t, hex.EncodeToString(sum[:]), l.SHA256Fingerprint)
	assert.Len(t, l.SHA1Fingerprint, 40)
	assert.Equal(t, cert.NotAfter.UTC().Format("2006-01-02T15:04:05Z07:00"), l.NotAfter)
	assert.Equal(t, cert.SerialNumber.String(), l.SerialNumber)

	_, err = p.ReadData(context.Background(), &pb.ReadDataRequest{Type: "tls_certificate_data", ConfigJson: []byte(`{"content":"nothing"}`)})
	assert.ErrorContains(t, err, "no PEM certificate")
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	require.NoError(t, err)
	return b
}
