package tls

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"testing"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLocalCA(t *testing.T) {
	ctx := context.Background()
	p := New()
	caKey := newKey(t, `{"algorithm":"ECDSA","ecdsaCurve":"P384"}`)
	caCfg, _ := json.Marshal(map[string]any{
		"privateKeyPem": caKey.PrivateKeyPEM, "subject": map[string]any{"commonName": "Picklr Test CA"},
		"validityPeriodHours": 48, "allowedUses": []string{"cert_signing", "crl_signing"}, "isCaCertificate": true,
	})
	res, err := p.Apply(ctx, &pb.ApplyRequest{Type: "tls_self_signed_cert", DesiredConfigJson: caCfg})
	require.NoError(t, err)
	ca, caState := parseCert(t, res.NewStateJson)
	assert.True(t, ca.IsCA)

	serverKey := newKey(t, `{"algorithm":"RSA"}`)
	csrCfg, _ := json.Marshal(map[string]any{"privateKeyPem": serverKey.PrivateKeyPEM, "subject": map[string]any{"commonName": "api.test"}, "dnsNames": []string{"api.test"}})
	res, err = p.Apply(ctx, &pb.ApplyRequest{Type: "tls_cert_request", DesiredConfigJson: csrCfg})
	require.NoError(t, err)
	var csr CertRequestState
	require.NoError(t, json.Unmarshal(res.NewStateJson, &csr))

	certCfg, _ := json.Marshal(map[string]any{
		"certRequestPem": csr.CertRequestPEM, "caPrivateKeyPem": caKey.PrivateKeyPEM, "caCertPem": caState.CertPEM,
		"validityPeriodHours": 24, "allowedUses": []string{"digital_signature", "key_encipherment", "server_auth"},
	})
	res, err = p.Apply(ctx, &pb.ApplyRequest{Type: "tls_locally_signed_cert", DesiredConfigJson: certCfg})
	require.NoError(t, err)
	cert, _ := parseCert(t, res.NewStateJson)
	assert.Equal(t, "api.test", cert.Subject.CommonName)
	assert.Equal(t, ca.SubjectKeyId, cert.AuthorityKeyId)

	roots := x509.NewCertPool()
	roots.AddCert(ca)
	_, err = cert.Verify(x509.VerifyOptions{DNSName: "api.test", Roots: roots})
	require.NoError(t, err, "chains to the CA")

	// A certificate that isn't a CA can't sign.
	leafCfg, _ := json.Marshal(map[string]any{
		"certRequestPem": csr.CertRequestPEM, "caPrivateKeyPem": serverKey.PrivateKeyPEM, "caCertPem": mustCertPEM(t, res.NewStateJson),
		"validityPeriodHours": 1, "allowedUses": []string{"server_auth"},
	})
	_, err = p.Apply(ctx, &pb.ApplyRequest{Type: "tls_locally_signed_cert", DesiredConfigJson: leafCfg})
	assert.ErrorContains(t, err, "not a CA certificate")
	badCfg, _ := json.Marshal(map[string]any{"certRequestPem": caState.CertPEM, "caPrivateKeyPem": caKey.PrivateKeyPEM, "caCertPem": caState.CertPEM, "validityPeriodHours": 1})
	_, err = p.Apply(ctx, &pb.ApplyRequest{Type: "tls_locally_signed_cert", DesiredConfigJson: badCfg})
	assert.ErrorContains(t, err, `want "CERTIFICATE REQUEST"`)
}

func mustCertPEM(t *testing.T, state []byte) string {
	var st CertState
	require.NoError(t, json.Unmarshal(state, &st))
	return st.CertPEM
}
