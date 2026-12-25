package tls

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rsa"
	"encoding/json"
	"fmt"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

// PublicKeyData is what a tls_public_key_data source records.
type PublicKeyData struct {
	Algorithm                  string `json:"algorithm"`
	PublicKeyPEM               string `json:"public_key_pem"`
	PublicKeyOpenSSH           string `json:"public_key_openssh"`
	PublicKeyFingerprintMD5    string `json:"public_key_fingerprint_md5"`
	PublicKeyFingerprintSHA256 string `json:"public_key_fingerprint_sha256"`
}

// ReadData reads the tls data sources: tls_public_key_data (the public half
// of a private key, in the encodings tls_private_key records) and
// tls_certificate_data.
func (p *Provider) ReadData(ctx context.Context, req *pb.ReadDataRequest) (*pb.ReadDataResponse, error) {
	var (
		v   any
		err error
	)
	switch req.Type {
	case "tls_public_key_data":
		v, err = readPublicKeyData(req.ConfigJson)
	case "tls_certificate_data":
		v, err = readCertificateData(req.ConfigJson)
	default:
		return nil, fmt.Errorf("unknown data source type %s", req.Type)
	}
	if err != nil {
		return nil, err
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return &pb.ReadDataResponse{StateJson: b}, nil
}

func readPublicKeyData(config []byte) (any, error) {
	var cfg struct {
		PrivateKeyPEM string `json:"privateKeyPem"`
	}
	if err := json.Unmarshal(config, &cfg); err != nil {
		return nil, fmt.Errorf("failed to parse config: %w", err)
	}
	key, err := parsePrivateKey(cfg.PrivateKeyPEM)
	if err != nil {
		return nil, fmt.Errorf("tls_public_key_data: privateKeyPem: %w", err)
	}
	st, err := privateKeyState(key)
	if err != nil {
		return nil, fmt.Errorf("tls_public_key_data: %w", err)
	}
	return PublicKeyData{
		Algorithm:                  keyAlgorithm(key),
		PublicKeyPEM:               st.PublicKeyPEM,
		PublicKeyOpenSSH:           st.PublicKeyOpenSSH,
		PublicKeyFingerprintMD5:    st.PublicKeyFingerprintMD5,
		PublicKeyFingerprintSHA256: st.PublicKeyFingerprintSHA256,
	}, nil
}

// keyAlgorithm names a key's algorithm as tls_private_key's setting does.
func keyAlgorithm(key crypto.Signer) string {
	switch key.(type) {
	case *rsa.PrivateKey:
		return "RSA"
	case *ecdsa.PrivateKey:
		return "ECDSA"
	case ed25519.PrivateKey:
		return "ED25519"
	}
	return ""
}
