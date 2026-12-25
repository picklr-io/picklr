package tls

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/md5"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"strings"
)

// PrivateKeyConfig is a tls_private_key's configuration.
type PrivateKeyConfig struct {
	Algorithm  string            `json:"algorithm"`
	RSABits    int               `json:"rsaBits"`
	ECDSACurve string            `json:"ecdsaCurve"`
	Triggers   map[string]string `json:"triggers"`
}

// PrivateKeyState records the key in the encodings other tools want.
type PrivateKeyState struct {
	PrivateKeyPEM              string `json:"private_key_pem"`
	PrivateKeyPEMPKCS8         string `json:"private_key_pem_pkcs8"`
	PublicKeyPEM               string `json:"public_key_pem"`
	PublicKeyOpenSSH           string `json:"public_key_openssh"`
	PublicKeyFingerprintMD5    string `json:"public_key_fingerprint_md5"`
	PublicKeyFingerprintSHA256 string `json:"public_key_fingerprint_sha256"`
}

var curves = map[string]elliptic.Curve{
	"P224": elliptic.P224(),
	"P256": elliptic.P256(),
	"P384": elliptic.P384(),
	"P521": elliptic.P521(),
}

func applyPrivateKey(config []byte) (any, error) {
	var c PrivateKeyConfig
	if err := json.Unmarshal(config, &c); err != nil {
		return nil, fmt.Errorf("failed to unmarshal config: %w", err)
	}
	key, err := generateKey(c)
	if err != nil {
		return nil, err
	}
	return privateKeyState(key)
}

func generateKey(c PrivateKeyConfig) (crypto.Signer, error) {
	switch c.Algorithm {
	case "", "RSA":
		bits := c.RSABits
		if bits == 0 {
			bits = 2048
		}
		if bits < 2048 {
			return nil, fmt.Errorf("rsaBits %d is below 2048", bits)
		}
		return rsa.GenerateKey(rand.Reader, bits)
	case "ECDSA":
		name := c.ECDSACurve
		if name == "" {
			name = "P256"
		}
		curve, ok := curves[name]
		if !ok {
			return nil, fmt.Errorf("unknown ecdsaCurve %q", c.ECDSACurve)
		}
		return ecdsa.GenerateKey(curve, rand.Reader)
	case "ED25519":
		_, key, err := ed25519.GenerateKey(rand.Reader)
		return key, err
	}
	return nil, fmt.Errorf("unknown algorithm %q", c.Algorithm)
}

func privateKeyState(key crypto.Signer) (PrivateKeyState, error) {
	var st PrivateKeyState
	pkcs8, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return st, err
	}
	st.PrivateKeyPEMPKCS8 = encodePEM("PRIVATE KEY", pkcs8)
	switch k := key.(type) {
	case *rsa.PrivateKey:
		st.PrivateKeyPEM = encodePEM("RSA PRIVATE KEY", x509.MarshalPKCS1PrivateKey(k))
	case *ecdsa.PrivateKey:
		der, err := x509.MarshalECPrivateKey(k)
		if err != nil {
			return st, err
		}
		st.PrivateKeyPEM = encodePEM("EC PRIVATE KEY", der)
	default:
		st.PrivateKeyPEM = st.PrivateKeyPEMPKCS8
	}
	pub, err := x509.MarshalPKIXPublicKey(key.Public())
	if err != nil {
		return st, err
	}
	st.PublicKeyPEM = encodePEM("PUBLIC KEY", pub)
	if wire := sshPublicKey(key.Public()); wire != nil {
		st.PublicKeyOpenSSH = sshKeyType(wire) + " " + base64.StdEncoding.EncodeToString(wire) + "\n"
		sum := md5.Sum(wire)
		hexes := make([]string, len(sum))
		for i, b := range sum {
			hexes[i] = fmt.Sprintf("%02x", b)
		}
		st.PublicKeyFingerprintMD5 = strings.Join(hexes, ":")
		sha := sha256.Sum256(wire)
		st.PublicKeyFingerprintSHA256 = "SHA256:" + base64.RawStdEncoding.EncodeToString(sha[:])
	}
	return st, nil
}

func encodePEM(blockType string, der []byte) string {
	return string(pem.EncodeToMemory(&pem.Block{Type: blockType, Bytes: der}))
}

// sshPublicKey encodes a public key in the SSH wire format (RFC 4253,
// 5656, 8709), or returns nil for keys SSH has no format for (P-224).
func sshPublicKey(pub crypto.PublicKey) []byte {
	switch k := pub.(type) {
	case *rsa.PublicKey:
		return sshWire([]byte("ssh-rsa"), mpint(big.NewInt(int64(k.E))), mpint(k.N))
	case *ecdsa.PublicKey:
		var id string
		switch k.Curve {
		case elliptic.P256():
			id = "nistp256"
		case elliptic.P384():
			id = "nistp384"
		case elliptic.P521():
			id = "nistp521"
		default:
			return nil
		}
		point, err := k.ECDH()
		if err != nil {
			return nil
		}
		return sshWire([]byte("ecdsa-sha2-"+id), []byte(id), point.Bytes())
	case ed25519.PublicKey:
		return sshWire([]byte("ssh-ed25519"), []byte(k))
	}
	return nil
}

// sshWire joins length-prefixed strings.
func sshWire(fields ...[]byte) []byte {
	var out []byte
	for _, f := range fields {
		out = binary.BigEndian.AppendUint32(out, uint32(len(f)))
		out = append(out, f...)
	}
	return out
}

// mpint encodes a non-negative integer as an SSH mpint body.
func mpint(n *big.Int) []byte {
	b := n.Bytes()
	if len(b) > 0 && b[0]&0x80 != 0 {
		b = append([]byte{0}, b...)
	}
	return b
}

// sshKeyType reads the key type, the first string of a wire-format key.
func sshKeyType(wire []byte) string {
	n := binary.BigEndian.Uint32(wire)
	return string(wire[4 : 4+n])
}
