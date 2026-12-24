package e2e

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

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
