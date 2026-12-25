package tls

import (
	"context"
	"encoding/json"
	"testing"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPublicKeyData(t *testing.T) {
	for _, alg := range []string{"RSA", "ECDSA", "ED25519"} {
		t.Run(alg, func(t *testing.T) {
			v, err := applyPrivateKey([]byte(`{"algorithm":"` + alg + `"}`))
			require.NoError(t, err)
			key := v.(PrivateKeyState)
			for _, pemText := range []string{key.PrivateKeyPEM, key.PrivateKeyPEMPKCS8} {
				in, _ := json.Marshal(map[string]string{"privateKeyPem": pemText})
				resp, err := New().ReadData(context.Background(), &pb.ReadDataRequest{Type: "tls_public_key_data", ConfigJson: in})
				require.NoError(t, err)
				var out PublicKeyData
				require.NoError(t, json.Unmarshal(resp.StateJson, &out))
				assert.Equal(t, alg, out.Algorithm)
				assert.Equal(t, key.PublicKeyPEM, out.PublicKeyPEM)
				assert.Equal(t, key.PublicKeyOpenSSH, out.PublicKeyOpenSSH)
				assert.Equal(t, key.PublicKeyFingerprintSHA256, out.PublicKeyFingerprintSHA256)
				assert.NotContains(t, string(resp.StateJson), "PRIVATE KEY")
			}
		})
	}
	_, err := New().ReadData(context.Background(), &pb.ReadDataRequest{Type: "tls_public_key_data", ConfigJson: []byte(`{"privateKeyPem":"nope"}`)})
	assert.ErrorContains(t, err, "no PEM block")
}
