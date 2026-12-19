package state

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/picklr-io/picklr/internal/eval"
	"github.com/picklr-io/picklr/internal/ir"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// stateServer is a minimal Terraform-style HTTP state server.
type stateServer struct {
	mu      sync.Mutex
	body    []byte
	lock    *httpLockInfo
	writeID string // ID query parameter of the last write
	user    string
	pass    string
}

func (s *stateServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if user, pass, _ := r.BasicAuth(); user != s.user || pass != s.pass {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	switch r.Method {
	case http.MethodGet:
		if s.body == nil {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Write(s.body)
	case http.MethodPost:
		s.body, _ = io.ReadAll(r.Body)
		s.writeID = r.URL.Query().Get("ID")
	case "LOCK":
		var info httpLockInfo
		json.NewDecoder(r.Body).Decode(&info)
		if s.lock != nil {
			w.WriteHeader(http.StatusLocked)
			json.NewEncoder(w).Encode(s.lock)
			return
		}
		s.lock = &info
	case "UNLOCK":
		var info httpLockInfo
		json.NewDecoder(r.Body).Decode(&info)
		if s.lock == nil || s.lock.ID != info.ID {
			w.WriteHeader(http.StatusConflict)
			return
		}
		s.lock = nil
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func TestHTTPBackend(t *testing.T) {
	srv := &stateServer{user: "picklr", pass: "secret"}
	ts := httptest.NewServer(srv)
	defer ts.Close()

	ctx := context.Background()
	evaluator := eval.NewEvaluator(t.TempDir())
	settings := map[string]string{
		"type":         "http",
		"address":      ts.URL + "/state/app",
		"lock_address": ts.URL + "/state/app",
		"username":     "picklr",
	}
	t.Setenv("PICKLR_HTTP_PASSWORD", "secret")

	b, err := Open(settings, t.TempDir(), "default", evaluator)
	require.NoError(t, err)

	// No state yet.
	s, err := b.Read(ctx)
	require.NoError(t, err)
	assert.Equal(t, 0, s.Serial)
	assert.Empty(t, s.Resources)

	// Write under a lock, then read it back.
	require.NoError(t, b.Lock())
	s.Serial = 1
	s.Resources = []*ir.ResourceState{{Type: "null_resource", Name: "db", Provider: "null", Inputs: map[string]any{"a": "b"}}}
	require.NoError(t, b.Write(ctx, s))
	assert.NotEmpty(t, srv.writeID, "writes carry the lock ID")
	assert.Equal(t, srv.lock.ID, srv.writeID)

	// A second client can't take the lock.
	other, err := Open(settings, t.TempDir(), "default", evaluator)
	require.NoError(t, err)
	err = other.Lock()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "state is locked")
	var locked *LockedError
	require.ErrorAs(t, err, &locked)
	assert.Equal(t, srv.lock.ID, locked.ID)
	assert.Contains(t, err.Error(), "picklr force-unlock "+locked.ID)

	// Force-unlocking with a wrong ID fails; with the right one it works.
	assert.Error(t, other.ForceUnlock("wrong"))
	require.NoError(t, other.ForceUnlock(locked.ID))
	assert.Nil(t, srv.lock)
	require.NoError(t, b.Lock())

	require.NoError(t, b.Unlock())
	assert.Nil(t, srv.lock)
	require.NoError(t, other.Lock())
	require.NoError(t, other.Unlock())

	got, err := other.Read(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, got.Serial)
	require.Len(t, got.Resources, 1)
	assert.Equal(t, "db", got.Resources[0].Name)
	assert.Equal(t, s.Lineage, got.Lineage)
}

func TestHTTPBackendErrors(t *testing.T) {
	ts := httptest.NewServer(&stateServer{user: "picklr", pass: "secret"})
	defer ts.Close()

	b, err := Open(map[string]string{"type": "http", "address": ts.URL}, t.TempDir(), "default", eval.NewEvaluator(t.TempDir()))
	require.NoError(t, err)
	_, err = b.Read(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "401")

	_, err = Open(map[string]string{"type": "http"}, t.TempDir(), "default", nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "address")

	_, err = Open(map[string]string{"type": "http", "address": ts.URL}, t.TempDir(), "dev", nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "workspaces")
}
