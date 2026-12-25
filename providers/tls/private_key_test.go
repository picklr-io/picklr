package tls

import (
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPrivateKeys(t *testing.T) {
	ctx := context.Background()
	p := New()
	for _, tc := range []struct {
		config, pemType, sshType string
		check                    func(any) bool
	}{
		{`{"algorithm":"RSA","rsaBits":2048}`, "RSA PRIVATE KEY", "ssh-rsa", func(k any) bool { _, ok := k.(*rsa.PrivateKey); return ok }},
		{`{"algorithm":"ECDSA","ecdsaCurve":"P384"}`, "EC PRIVATE KEY", "ecdsa-sha2-nistp384", func(k any) bool { _, ok := k.(*ecdsa.PrivateKey); return ok }},
		{`{"algorithm":"ED25519"}`, "PRIVATE KEY", "ssh-ed25519", func(k any) bool { _, ok := k.(ed25519.PrivateKey); return ok }},
	} {
		res, err := p.Apply(ctx, &pb.ApplyRequest{Type: "tls_private_key", DesiredConfigJson: []byte(tc.config)})
		require.NoError(t, err, tc.config)
		var st PrivateKeyState
		require.NoError(t, json.Unmarshal(res.NewStateJson, &st))
		block, _ := pem.Decode([]byte(st.PrivateKeyPEM))
		require.NotNil(t, block)
		assert.Equal(t, tc.pemType, block.Type)
		block, _ = pem.Decode([]byte(st.PrivateKeyPEMPKCS8))
		key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		require.NoError(t, err)
		assert.True(t, tc.check(key), tc.config)
		assert.True(t, strings.HasPrefix(st.PublicKeyOpenSSH, tc.sshType+" "), st.PublicKeyOpenSSH)
		assert.True(t, strings.HasPrefix(st.PublicKeyFingerprintSHA256, "SHA256:"))
		assert.Len(t, strings.Split(st.PublicKeyFingerprintMD5, ":"), 16)
		checkSSHKeygen(t, st)
	}

	// P-224 has no SSH encoding.
	res, err := p.Apply(ctx, &pb.ApplyRequest{Type: "tls_private_key", DesiredConfigJson: []byte(`{"algorithm":"ECDSA","ecdsaCurve":"P224"}`)})
	require.NoError(t, err)
	var st PrivateKeyState
	require.NoError(t, json.Unmarshal(res.NewStateJson, &st))
	assert.Empty(t, st.PublicKeyOpenSSH)
	assert.NotEmpty(t, st.PublicKeyPEM)

	_, err = p.Apply(ctx, &pb.ApplyRequest{Type: "tls_private_key", DesiredConfigJson: []byte(`{"algorithm":"DSA"}`)})
	assert.ErrorContains(t, err, "unknown algorithm")
}

// checkSSHKeygen compares the OpenSSH public key and fingerprint with
// ssh-keygen's, when it is installed.
func checkSSHKeygen(t *testing.T, st PrivateKeyState) {
	if _, err := exec.LookPath("ssh-keygen"); err != nil {
		return
	}
	path := filepath.Join(t.TempDir(), "key.pub")
	require.NoError(t, os.WriteFile(path, []byte(st.PublicKeyOpenSSH), 0o600))
	out, err := exec.Command("ssh-keygen", "-l", "-E", "sha256", "-f", path).Output()
	require.NoError(t, err)
	assert.Contains(t, string(out), st.PublicKeyFingerprintSHA256)
	out, err = exec.Command("ssh-keygen", "-l", "-E", "md5", "-f", path).Output()
	require.NoError(t, err)
	assert.Contains(t, string(out), "MD5:"+st.PublicKeyFingerprintMD5)
}
