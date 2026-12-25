package tls

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"testing"
	"time"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newKey(t *testing.T, config string) PrivateKeyState {
	t.Helper()
	v, err := applyPrivateKey([]byte(config))
	require.NoError(t, err)
	return v.(PrivateKeyState)
}

func parseCert(t *testing.T, state []byte) (*x509.Certificate, CertState) {
	t.Helper()
	var st CertState
	require.NoError(t, json.Unmarshal(state, &st))
	block, _ := pem.Decode([]byte(st.CertPEM))
	require.NotNil(t, block)
	cert, err := x509.ParseCertificate(block.Bytes)
	require.NoError(t, err)
	return cert, st
}

func TestSelfSignedCert(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	p := New()
	p.now = func() time.Time { return now }
	for _, keyConfig := range []string{`{"algorithm":"RSA"}`, `{"algorithm":"ECDSA"}`, `{"algorithm":"ED25519"}`} {
		key := newKey(t, keyConfig)
		cfg, _ := json.Marshal(map[string]any{
			"privateKeyPem":       key.PrivateKeyPEM,
			"subject":             map[string]any{"commonName": "example.test", "organization": "Picklr", "country": nil},
			"dnsNames":            []string{"example.test", "www.example.test"},
			"ipAddresses":         []string{"127.0.0.1"},
			"validityPeriodHours": 24,
			"earlyRenewalHours":   2,
			"allowedUses":         []string{"digital_signature", "key_encipherment", "server_auth"},
		})
		res, err := p.Apply(ctx, &pb.ApplyRequest{Type: "tls_self_signed_cert", DesiredConfigJson: cfg})
		require.NoError(t, err, keyConfig)
		cert, st := parseCert(t, res.NewStateJson)
		assert.Equal(t, "example.test", cert.Subject.CommonName)
		assert.Equal(t, []string{"Picklr"}, cert.Subject.Organization)
		assert.Equal(t, []string{"example.test", "www.example.test"}, cert.DNSNames)
		assert.Equal(t, "127.0.0.1", cert.IPAddresses[0].String())
		assert.Equal(t, []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, cert.ExtKeyUsage)
		assert.False(t, cert.IsCA)
		assert.Equal(t, "2026-12-26T12:00:00Z", st.ValidityEndTime)
		require.NoError(t, cert.CheckSignature(cert.SignatureAlgorithm, cert.RawTBSCertificate, cert.Signature), "self-signed")

		// Within the early renewal window, it is replaced.
		plan, err := p.Plan(ctx, &pb.PlanRequest{Type: "tls_self_signed_cert", DesiredConfigJson: cfg, PriorInputsJson: cfg, PriorStateJson: res.NewStateJson})
		require.NoError(t, err)
		assert.Equal(t, pb.PlanResponse_NOOP, plan.Action)
		p.now = func() time.Time { return now.Add(22 * time.Hour) }
		plan, err = p.Plan(ctx, &pb.PlanRequest{Type: "tls_self_signed_cert", DesiredConfigJson: cfg, PriorInputsJson: cfg, PriorStateJson: res.NewStateJson})
		require.NoError(t, err)
		assert.Equal(t, pb.PlanResponse_REPLACE, plan.Action)
		assert.Equal(t, []string{"renewal"}, plan.RequiresReplace)
		p.now = func() time.Time { return now }
	}
	assert.True(t, p.AlwaysPlan("tls_self_signed_cert"))
	assert.False(t, p.AlwaysPlan("tls_private_key"))

	key := newKey(t, `{"algorithm":"ECDSA"}`)
	_, err := p.Apply(ctx, &pb.ApplyRequest{Type: "tls_self_signed_cert", DesiredConfigJson: []byte(`{"privateKeyPem":"nope","validityPeriodHours":1}`)})
	assert.ErrorContains(t, err, "no PEM block")
	cfg, _ := json.Marshal(map[string]any{"privateKeyPem": key.PrivateKeyPEM, "validityPeriodHours": 1, "allowedUses": []string{"cert_signing"}, "isCaCertificate": true, "ipAddresses": []string{"nope"}})
	_, err = p.Apply(ctx, &pb.ApplyRequest{Type: "tls_self_signed_cert", DesiredConfigJson: cfg})
	assert.ErrorContains(t, err, "not an IP address")
}
