package state

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"os"
)

// httpTLSConfig builds the HTTP backend's TLS settings from ca_certificate,
// client_certificate/client_private_key and skip_cert_verification; nil
// when none is set, so Go's defaults apply.
func httpTLSConfig(config map[string]string) (*tls.Config, error) {
	caFile := config["ca_certificate"]
	certFile, keyFile := config["client_certificate"], config["client_private_key"]
	skip := config["skip_cert_verification"] == "true"
	if caFile == "" && certFile == "" && keyFile == "" && !skip {
		return nil, nil
	}
	cfg := &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: skip}
	if caFile != "" {
		pem, err := os.ReadFile(caFile)
		if err != nil {
			return nil, fmt.Errorf("caCertificate: %w", err)
		}
		pool, err := x509.SystemCertPool()
		if err != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("caCertificate %s holds no PEM certificates", caFile)
		}
		cfg.RootCAs = pool
	}
	switch {
	case certFile != "" && keyFile != "":
		cert, err := tls.LoadX509KeyPair(certFile, keyFile)
		if err != nil {
			return nil, fmt.Errorf("clientCertificate %s / clientPrivateKey %s: %w", certFile, keyFile, err)
		}
		cfg.Certificates = []tls.Certificate{cert}
	case certFile != "":
		return nil, fmt.Errorf("clientCertificate needs clientPrivateKey")
	case keyFile != "":
		return nil, fmt.Errorf("clientPrivateKey needs clientCertificate")
	}
	return cfg, nil
}
