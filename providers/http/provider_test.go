package http

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func read(t *testing.T, p *Provider, cfg map[string]any) (Response, error) {
	t.Helper()
	in, err := json.Marshal(cfg)
	require.NoError(t, err)
	resp, err := p.ReadData(context.Background(), &pb.ReadDataRequest{Type: "http_data", ConfigJson: in})
	if err != nil {
		return Response{}, err
	}
	var out Response
	require.NoError(t, json.Unmarshal(resp.StateJson, &out))
	return out, nil
}

func TestRequest(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("X-Method", r.Method)
		w.Header().Add("X-Multi", "a")
		w.Header().Add("X-Multi", "b")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(r.Header.Get("Authorization") + "|" + string(body)))
	}))
	defer srv.Close()
	out, err := read(t, New(), map[string]any{
		"url":                 srv.URL + "/v1",
		"method":              "POST",
		"requestHeaders":      map[string]any{"Authorization": "Bearer t"},
		"requestBody":         `{"a":1}`,
		"expectedStatusCodes": []any{200, 201},
	})
	require.NoError(t, err)
	assert.Equal(t, 201, out.StatusCode)
	assert.Equal(t, `Bearer t|{"a":1}`, out.ResponseBody)
	assert.Equal(t, "POST", out.ResponseHeaders["X-Method"])
	assert.Equal(t, "a, b", out.ResponseHeaders["X-Multi"])
	assert.NotEmpty(t, out.ResponseBodyBase64)
}

func TestUnexpectedStatus(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		http.Error(w, "no such thing", http.StatusNotFound)
	}))
	defer srv.Close()
	_, err := read(t, New(), map[string]any{"url": srv.URL, "retries": 3})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "404 Not Found, expected 200: no such thing")
	assert.Equal(t, int32(1), calls.Load(), "a 4xx isn't retried")
}

func TestRetriesServerErrors(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) < 3 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()
	p := &Provider{retryWait: time.Millisecond}
	out, err := read(t, p, map[string]any{"url": srv.URL, "retries": 2})
	require.NoError(t, err)
	assert.Equal(t, "ok", out.ResponseBody)
	assert.Equal(t, int32(3), calls.Load())

	calls.Store(0)
	_, err = read(t, p, map[string]any{"url": srv.URL, "retries": 1})
	assert.ErrorContains(t, err, "502")
}

func TestTLS(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte{0xff, 0xfe})
	}))
	defer srv.Close()
	p := &Provider{retryWait: time.Millisecond}
	_, err := read(t, p, map[string]any{"url": srv.URL, "retries": 0})
	assert.Error(t, err, "untrusted certificate")
	out, err := read(t, p, map[string]any{"url": srv.URL, "insecure": true})
	require.NoError(t, err)
	assert.Equal(t, "", out.ResponseBody, "binary body")
	assert.Equal(t, "//4=", out.ResponseBodyBase64)
	_, err = read(t, p, map[string]any{"url": srv.URL, "caCertificate": "nope"})
	assert.ErrorContains(t, err, "no PEM certificate")
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	_, err = read(t, p, map[string]any{"url": srv.URL, "caCertificate": string(ca)})
	assert.NoError(t, err, "trusted through caCertificate")
}
