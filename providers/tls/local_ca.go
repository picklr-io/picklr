package tls

import (
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
)

// CertRequestConfig is a tls_cert_request's configuration.
type CertRequestConfig struct {
	PrivateKeyPEM string            `json:"privateKeyPem"`
	Subject       *SubjectConfig    `json:"subject"`
	DNSNames      []string          `json:"dnsNames"`
	IPAddresses   []string          `json:"ipAddresses"`
	URIs          []string          `json:"uris"`
	Triggers      map[string]string `json:"triggers"`
}

// CertRequestState records the request.
type CertRequestState struct {
	CertRequestPEM string `json:"cert_request_pem"`
}

func applyCertRequest(config []byte) (any, error) {
	var c CertRequestConfig
	if err := json.Unmarshal(config, &c); err != nil {
		return nil, fmt.Errorf("failed to unmarshal config: %w", err)
	}
	key, err := parsePrivateKey(c.PrivateKeyPEM)
	if err != nil {
		return nil, fmt.Errorf("privateKeyPem: %w", err)
	}
	tmpl := &x509.CertificateRequest{Subject: c.Subject.name()}
	if tmpl.DNSNames, tmpl.IPAddresses, tmpl.URIs, err = addNames(c.DNSNames, c.IPAddresses, c.URIs); err != nil {
		return nil, err
	}
	der, err := x509.CreateCertificateRequest(rand.Reader, tmpl, key)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}
	return CertRequestState{CertRequestPEM: encodePEM("CERTIFICATE REQUEST", der)}, nil
}

// LocallySignedConfig is a tls_locally_signed_cert's configuration.
type LocallySignedConfig struct {
	CertConfig
	CertRequestPEM  string `json:"certRequestPem"`
	CAPrivateKeyPEM string `json:"caPrivateKeyPem"`
	CACertPEM       string `json:"caCertPem"`
}

func (p *Provider) applyLocallySigned(config []byte) (any, error) {
	var c LocallySignedConfig
	if err := json.Unmarshal(config, &c); err != nil {
		return nil, fmt.Errorf("failed to unmarshal config: %w", err)
	}
	csr, err := parsePEM(c.CertRequestPEM, "CERTIFICATE REQUEST", x509.ParseCertificateRequest)
	if err != nil {
		return nil, fmt.Errorf("certRequestPem: %w", err)
	}
	if err := csr.CheckSignature(); err != nil {
		return nil, fmt.Errorf("certRequestPem: %w", err)
	}
	ca, err := parsePEM(c.CACertPEM, "CERTIFICATE", x509.ParseCertificate)
	if err != nil {
		return nil, fmt.Errorf("caCertPem: %w", err)
	}
	if !ca.IsCA {
		return nil, fmt.Errorf("caCertPem is not a CA certificate (set isCaCertificate on it)")
	}
	caKey, err := parsePrivateKey(c.CAPrivateKeyPEM)
	if err != nil {
		return nil, fmt.Errorf("caPrivateKeyPem: %w", err)
	}
	tmpl, err := c.template(p.now())
	if err != nil {
		return nil, err
	}
	tmpl.Subject = csr.Subject
	tmpl.DNSNames, tmpl.IPAddresses, tmpl.URIs = csr.DNSNames, csr.IPAddresses, csr.URIs
	tmpl.AuthorityKeyId = ca.SubjectKeyId
	return sign(c.CertConfig, tmpl, ca, csr.PublicKey, caKey)
}

// parsePEM decodes one PEM block of the given type.
func parsePEM[T any](s, blockType string, parse func([]byte) (T, error)) (T, error) {
	var zero T
	block, _ := pem.Decode([]byte(s))
	if block == nil {
		return zero, fmt.Errorf("no PEM block found")
	}
	if block.Type != blockType {
		return zero, fmt.Errorf("found a %q PEM block, want %q", block.Type, blockType)
	}
	return parse(block.Bytes)
}
