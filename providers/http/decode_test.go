package http

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDecodeResponse(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		switch r.URL.Path {
		case "/release.json":
			_, _ = w.Write([]byte(`{"tag_name":"v1.4.0","assets":[{"name":"linux.tar.gz"}]}`))
		case "/config.yaml":
			_, _ = w.Write([]byte("region: eu-west-1\nreplicas: 3\n"))
		default:
			_, _ = w.Write([]byte("not json"))
		}
	}))
	defer srv.Close()

	out, err := read(t, New(), map[string]any{"url": srv.URL + "/release.json", "decode": "json"})
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"tag_name": "v1.4.0", "assets": []any{map[string]any{"name": "linux.tar.gz"}}}, out.Decoded)

	out, err = read(t, New(), map[string]any{"url": srv.URL + "/config.yaml", "decode": "yaml"})
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"region": "eu-west-1", "replicas": 3.0}, out.Decoded)

	out, err = read(t, New(), map[string]any{"url": srv.URL + "/release.json"})
	require.NoError(t, err)
	assert.Nil(t, out.Decoded, "no decode, no attribute")

	before := hits.Load()
	_, err = read(t, New(), map[string]any{"url": srv.URL + "/text", "decode": "json", "retries": 3})
	assert.ErrorContains(t, err, "decoding JSON")
	assert.Equal(t, before+1, hits.Load(), "a body that doesn't decode isn't retried")
}
