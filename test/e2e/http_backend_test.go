package e2e

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// stateServer is a minimal HTTP state server: GET, POST, LOCK and UNLOCK.
type stateServer struct {
	mu     sync.Mutex
	body   []byte
	locked bool
}

func (s *stateServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch r.Method {
	case http.MethodGet:
		if s.body == nil {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Write(s.body)
	case http.MethodPost:
		s.body, _ = io.ReadAll(r.Body)
	case "LOCK":
		if s.locked {
			w.WriteHeader(http.StatusLocked)
			return
		}
		s.locked = true
	case "UNLOCK":
		s.locked = false
	}
}

func (s *stateServer) state() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return string(s.body)
}

// httpBackendWith is httpBackendConfig with extra Backend.Http settings.
func httpBackendWith(url, settings string) string {
	return strings.Replace(fmt.Sprintf(httpBackendConfig, url, url), "  lockAddress", settings+"  lockAddress", 1)
}

// TestRemoteState_HTTPHeaders checks that configured headers and
// PICKLR_HTTP_HEADER_* variables go with every request.
func TestRemoteState_HTTPHeaders(t *testing.T) {
	store := &stateServer{}
	var mu sync.Mutex
	rejected := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer s3cret" || r.Header.Get("X-Team") != "infra" {
			mu.Lock()
			rejected++
			mu.Unlock()
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		store.ServeHTTP(w, r)
	}))
	defer srv.Close()

	dir := t.TempDir()
	writeConfig(t, dir, httpBackendWith(srv.URL, "  headers { [\"X-Team\"] = \"infra\" }\n"))

	// Without the token the server refuses, and the error says so.
	out, err := run(t, dir, "apply", "--auto-approve")
	require.Error(t, err)
	assert.Contains(t, out, "401")

	env := []string{"PICKLR_HTTP_HEADER_AUTHORIZATION=Bearer s3cret"}
	mu.Lock()
	rejected = 0
	mu.Unlock()
	out, err = runEnv(t, dir, env, "apply", "--auto-approve")
	require.NoError(t, err, out)
	assert.Contains(t, out, "1 added")
	assert.Contains(t, store.state(), `name = "db"`)
	out, err = runEnv(t, dir, env, "plan")
	require.NoError(t, err, out)
	assert.Contains(t, out, "No changes")
	mu.Lock()
	assert.Zero(t, rejected, "every request carried the headers")
	mu.Unlock()
}

// TestRemoteState_HTTPRetries checks that 5xx answers are retried up to
// retryMax times.
func TestRemoteState_HTTPRetries(t *testing.T) {
	store := &stateServer{}
	var mu sync.Mutex
	failures := 0 // the next this many requests get a 503
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		fail := failures > 0
		if fail {
			failures--
		}
		mu.Unlock()
		if fail {
			http.Error(w, "upstream unavailable", http.StatusServiceUnavailable)
			return
		}
		store.ServeHTTP(w, r)
	}))
	defer srv.Close()
	setFailures := func(n int) {
		mu.Lock()
		failures = n
		mu.Unlock()
	}

	dir := t.TempDir()
	writeConfig(t, dir, httpBackendWith(srv.URL, "  retryMax = 2\n  retryWaitMin = 0\n"))
	setFailures(2)
	out := mustRun(t, dir, "apply", "--auto-approve", "--log-level", "warn")
	assert.Contains(t, out, "1 added")
	assert.Contains(t, out, "retrying http backend request")
	assert.Contains(t, store.state(), `name = "db"`)

	// More failures than retries fail the command with the server's answer.
	setFailures(3)
	out, err := run(t, dir, "plan")
	require.Error(t, err)
	assert.Contains(t, out, "503 Service Unavailable: upstream unavailable")

	writeConfig(t, dir, httpBackendWith(srv.URL, "  retryMax = 0\n"))
	setFailures(1)
	_, err = run(t, dir, "plan")
	require.Error(t, err, "no retries")
}

// TestRemoteState_HTTPTLS checks caCertificate, client certificates for
// mutual TLS, and skipCertVerification.
func TestRemoteState_HTTPTLS(t *testing.T) {
	store := &stateServer{}
	srv := httptest.NewUnstartedServer(store)
	clientCert, clientKey := selfSignedPEM(t, "picklr-client")
	pool := x509.NewCertPool()
	require.True(t, pool.AppendCertsFromPEM(clientCert))
	srv.TLS = &tls.Config{ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: pool}
	srv.StartTLS()
	defer srv.Close()

	dir := t.TempDir()
	write := func(name string, data []byte) string {
		path := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(path, data, 0o600))
		return path
	}
	caFile := write("ca.pem", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}))
	certFile := write("client.pem", clientCert)
	keyFile := write("client-key.pem", clientKey)

	// Without the CA the server's certificate isn't trusted.
	writeConfig(t, dir, httpBackendWith(srv.URL, "  retryMax = 0\n"))
	out, err := run(t, dir, "plan")
	require.Error(t, err)
	assert.Contains(t, out, "certificate")

	// With the CA but no client certificate the server refuses the handshake.
	writeConfig(t, dir, httpBackendWith(srv.URL, fmt.Sprintf("  retryMax = 0\n  caCertificate = %q\n", caFile)))
	_, err = run(t, dir, "plan")
	require.Error(t, err)

	tlsSettings := fmt.Sprintf("  caCertificate = %q\n  clientCertificate = %q\n  clientPrivateKey = %q\n", caFile, certFile, keyFile)
	writeConfig(t, dir, httpBackendWith(srv.URL, tlsSettings))
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "1 added")
	assert.Contains(t, store.state(), `name = "db"`)

	// skipCertVerification trusts any server certificate.
	writeConfig(t, dir, httpBackendWith(srv.URL, fmt.Sprintf("  skipCertVerification = true\n  clientCertificate = %q\n  clientPrivateKey = %q\n", certFile, keyFile)))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// A bad file is named in the error.
	writeConfig(t, dir, httpBackendWith(srv.URL, "  caCertificate = \"missing.pem\"\n"))
	out, err = run(t, dir, "plan")
	require.Error(t, err)
	assert.Contains(t, out, "caCertificate: open missing.pem")
}

// selfSignedPEM returns a self-signed client certificate and its key.
func selfSignedPEM(t *testing.T, name string) (certPEM, keyPEM []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: name},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
		IsCA:                  true,
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	require.NoError(t, err)
	keyDER, err := x509.MarshalECPrivateKey(key)
	require.NoError(t, err)
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
}
