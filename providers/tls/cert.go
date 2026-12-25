package tls

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"net/url"
	"time"
)

// SubjectConfig is a certificate subject.
type SubjectConfig struct {
	CommonName         string   `json:"commonName"`
	Organization       string   `json:"organization"`
	OrganizationalUnit string   `json:"organizationalUnit"`
	Country            string   `json:"country"`
	Province           string   `json:"province"`
	Locality           string   `json:"locality"`
	StreetAddress      []string `json:"streetAddress"`
	PostalCode         string   `json:"postalCode"`
	SerialNumber       string   `json:"serialNumber"`
}

func (s *SubjectConfig) name() pkix.Name {
	var n pkix.Name
	if s == nil {
		return n
	}
	one := func(v string) []string {
		if v == "" {
			return nil
		}
		return []string{v}
	}
	n.CommonName = s.CommonName
	n.Organization = one(s.Organization)
	n.OrganizationalUnit = one(s.OrganizationalUnit)
	n.Country = one(s.Country)
	n.Province = one(s.Province)
	n.Locality = one(s.Locality)
	n.StreetAddress = s.StreetAddress
	n.PostalCode = one(s.PostalCode)
	n.SerialNumber = s.SerialNumber
	return n
}

// CertConfig holds what every certificate resource takes.
type CertConfig struct {
	ValidityPeriodHours int               `json:"validityPeriodHours"`
	EarlyRenewalHours   int               `json:"earlyRenewalHours"`
	AllowedUses         []string          `json:"allowedUses"`
	IsCACertificate     bool              `json:"isCaCertificate"`
	Triggers            map[string]string `json:"triggers"`
}

// SelfSignedConfig is a tls_self_signed_cert's configuration.
type SelfSignedConfig struct {
	CertConfig
	PrivateKeyPEM string         `json:"privateKeyPem"`
	Subject       *SubjectConfig `json:"subject"`
	DNSNames      []string       `json:"dnsNames"`
	IPAddresses   []string       `json:"ipAddresses"`
	URIs          []string       `json:"uris"`
}

// CertState records a signed certificate and its validity.
type CertState struct {
	CertPEM           string `json:"cert_pem"`
	ValidityStartTime string `json:"validity_start_time"`
	ValidityEndTime   string `json:"validity_end_time"`
	EarlyRenewalHours int    `json:"early_renewal_hours,omitempty"`
}

var keyUsages = map[string]x509.KeyUsage{
	"digital_signature":  x509.KeyUsageDigitalSignature,
	"content_commitment": x509.KeyUsageContentCommitment,
	"key_encipherment":   x509.KeyUsageKeyEncipherment,
	"data_encipherment":  x509.KeyUsageDataEncipherment,
	"key_agreement":      x509.KeyUsageKeyAgreement,
	"cert_signing":       x509.KeyUsageCertSign,
	"crl_signing":        x509.KeyUsageCRLSign,
	"encipher_only":      x509.KeyUsageEncipherOnly,
	"decipher_only":      x509.KeyUsageDecipherOnly,
}

var extKeyUsages = map[string]x509.ExtKeyUsage{
	"any_extended":     x509.ExtKeyUsageAny,
	"server_auth":      x509.ExtKeyUsageServerAuth,
	"client_auth":      x509.ExtKeyUsageClientAuth,
	"code_signing":     x509.ExtKeyUsageCodeSigning,
	"email_protection": x509.ExtKeyUsageEmailProtection,
	"timestamping":     x509.ExtKeyUsageTimeStamping,
	"ocsp_signing":     x509.ExtKeyUsageOCSPSigning,
}

// template starts a certificate valid from now with the configured uses.
func (c CertConfig) template(now time.Time) (*x509.Certificate, error) {
	if c.ValidityPeriodHours <= 0 {
		return nil, fmt.Errorf("validityPeriodHours must be positive")
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, err
	}
	now = now.UTC().Truncate(time.Second)
	t := &x509.Certificate{
		SerialNumber:          serial,
		NotBefore:             now,
		NotAfter:              now.Add(time.Duration(c.ValidityPeriodHours) * time.Hour),
		BasicConstraintsValid: true,
		IsCA:                  c.IsCACertificate,
	}
	for _, u := range c.AllowedUses {
		if k, ok := keyUsages[u]; ok {
			t.KeyUsage |= k
		} else if e, ok := extKeyUsages[u]; ok {
			t.ExtKeyUsage = append(t.ExtKeyUsage, e)
		} else {
			return nil, fmt.Errorf("unknown allowed use %q", u)
		}
	}
	return t, nil
}

// addNames sets a certificate's or request's subject alternative names.
func addNames(dnsNames, ipAddresses, uris []string) ([]string, []net.IP, []*url.URL, error) {
	var ips []net.IP
	for _, s := range ipAddresses {
		ip := net.ParseIP(s)
		if ip == nil {
			return nil, nil, nil, fmt.Errorf("%q is not an IP address", s)
		}
		ips = append(ips, ip)
	}
	var us []*url.URL
	for _, s := range uris {
		u, err := url.Parse(s)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("uri %q: %w", s, err)
		}
		us = append(us, u)
	}
	return dnsNames, ips, us, nil
}

// subjectKeyID is the SHA-1 of the public key's PKIX encoding (RFC 5280's
// method 1 uses the bit string; this is the common variant).
func subjectKeyID(pub crypto.PublicKey) ([]byte, error) {
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return nil, err
	}
	sum := sha1.Sum(der)
	return sum[:], nil
}

// sign creates the certificate and its state.
func sign(c CertConfig, tmpl, parent *x509.Certificate, pub crypto.PublicKey, signer crypto.Signer) (CertState, error) {
	id, err := subjectKeyID(pub)
	if err != nil {
		return CertState{}, err
	}
	tmpl.SubjectKeyId = id
	der, err := x509.CreateCertificate(rand.Reader, tmpl, parent, pub, signer)
	if err != nil {
		return CertState{}, fmt.Errorf("failed to sign certificate: %w", err)
	}
	return CertState{
		CertPEM:           encodePEM("CERTIFICATE", der),
		ValidityStartTime: tmpl.NotBefore.Format(time.RFC3339),
		ValidityEndTime:   tmpl.NotAfter.Format(time.RFC3339),
		EarlyRenewalHours: c.EarlyRenewalHours,
	}, nil
}

func (p *Provider) applySelfSigned(config []byte) (any, error) {
	var c SelfSignedConfig
	if err := json.Unmarshal(config, &c); err != nil {
		return nil, fmt.Errorf("failed to unmarshal config: %w", err)
	}
	key, err := parsePrivateKey(c.PrivateKeyPEM)
	if err != nil {
		return nil, fmt.Errorf("privateKeyPem: %w", err)
	}
	tmpl, err := c.template(p.now())
	if err != nil {
		return nil, err
	}
	tmpl.Subject = c.Subject.name()
	if tmpl.DNSNames, tmpl.IPAddresses, tmpl.URIs, err = addNames(c.DNSNames, c.IPAddresses, c.URIs); err != nil {
		return nil, err
	}
	return sign(c.CertConfig, tmpl, tmpl, key.Public(), key)
}

// parsePrivateKey reads a PKCS#1, SEC 1 or PKCS#8 PEM private key.
func parsePrivateKey(s string) (crypto.Signer, error) {
	block, _ := pem.Decode([]byte(s))
	if block == nil {
		return nil, fmt.Errorf("no PEM block found")
	}
	switch block.Type {
	case "RSA PRIVATE KEY":
		return x509.ParsePKCS1PrivateKey(block.Bytes)
	case "EC PRIVATE KEY":
		return x509.ParseECPrivateKey(block.Bytes)
	case "PRIVATE KEY":
		k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		if err != nil {
			return nil, err
		}
		switch k := k.(type) {
		case *rsa.PrivateKey:
			return k, nil
		case *ecdsa.PrivateKey:
			return k, nil
		case ed25519.PrivateKey:
			return k, nil
		}
		return nil, fmt.Errorf("unsupported key type %T", k)
	}
	return nil, fmt.Errorf("unsupported PEM block %q", block.Type)
}

// renewalDue reports whether a recorded certificate is within its early
// renewal window (or expired).
func (p *Provider) renewalDue(prior []byte) bool {
	var st CertState
	if err := json.Unmarshal(prior, &st); err != nil || st.ValidityEndTime == "" {
		return false
	}
	end, err := time.Parse(time.RFC3339, st.ValidityEndTime)
	if err != nil {
		return false
	}
	return !p.now().Before(end.Add(-time.Duration(st.EarlyRenewalHours) * time.Hour))
}

// certTypes are the resource types renewalDue checks.
var certTypes = map[string]bool{"tls_self_signed_cert": true, "tls_locally_signed_cert": true}

// AlwaysPlan asks the engine to plan certificates even with unchanged
// inputs, so an expiring one is replaced.
func (p *Provider) AlwaysPlan(resourceType string) bool { return certTypes[resourceType] }
