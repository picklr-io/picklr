package tls

import (
	"crypto/sha1"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"strings"
	"time"
)

// CertificateInfo describes one certificate of a tls_certificate_data
// source.
type CertificateInfo struct {
	Subject            string   `json:"subject"`
	Issuer             string   `json:"issuer"`
	SerialNumber       string   `json:"serial_number"`
	NotBefore          string   `json:"not_before"`
	NotAfter           string   `json:"not_after"`
	IsCA               bool     `json:"is_ca"`
	DNSNames           []string `json:"dns_names"`
	IPAddresses        []string `json:"ip_addresses"`
	SignatureAlgorithm string   `json:"signature_algorithm"`
	PublicKeyAlgorithm string   `json:"public_key_algorithm"`
	SHA1Fingerprint    string   `json:"sha1_fingerprint"`
	SHA256Fingerprint  string   `json:"sha256_fingerprint"`
	CertPEM            string   `json:"cert_pem"`
}

// CertificateData is what a tls_certificate_data source records: every
// certificate in `content`, in order (leaf first in a usual chain).
type CertificateData struct {
	Certificates []CertificateInfo `json:"certificates"`
}

func readCertificateData(config []byte) (any, error) {
	var cfg struct {
		Content string `json:"content"`
	}
	if err := json.Unmarshal(config, &cfg); err != nil {
		return nil, fmt.Errorf("failed to parse config: %w", err)
	}
	var out CertificateData
	rest := []byte(cfg.Content)
	for {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			break
		}
		if block.Type != "CERTIFICATE" {
			continue
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("tls_certificate_data: certificate %d: %w", len(out.Certificates)+1, err)
		}
		out.Certificates = append(out.Certificates, certificateInfo(cert))
	}
	if len(out.Certificates) == 0 {
		return nil, fmt.Errorf("tls_certificate_data: content holds no PEM certificate")
	}
	return out, nil
}

func certificateInfo(cert *x509.Certificate) CertificateInfo {
	sha1sum := sha1.Sum(cert.Raw)
	sha256sum := sha256.Sum256(cert.Raw)
	ips := make([]string, len(cert.IPAddresses))
	for i, ip := range cert.IPAddresses {
		ips[i] = ip.String()
	}
	dns := cert.DNSNames
	if dns == nil {
		dns = []string{}
	}
	return CertificateInfo{
		Subject:            cert.Subject.String(),
		Issuer:             cert.Issuer.String(),
		SerialNumber:       cert.SerialNumber.String(),
		NotBefore:          cert.NotBefore.UTC().Format(time.RFC3339),
		NotAfter:           cert.NotAfter.UTC().Format(time.RFC3339),
		IsCA:               cert.IsCA,
		DNSNames:           dns,
		IPAddresses:        ips,
		SignatureAlgorithm: cert.SignatureAlgorithm.String(),
		PublicKeyAlgorithm: cert.PublicKeyAlgorithm.String(),
		SHA1Fingerprint:    strings.ToLower(hex.EncodeToString(sha1sum[:])),
		SHA256Fingerprint:  strings.ToLower(hex.EncodeToString(sha256sum[:])),
		CertPEM:            encodePEM("CERTIFICATE", cert.Raw),
	}
}
