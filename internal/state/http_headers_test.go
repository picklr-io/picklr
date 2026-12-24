package state

import (
	"net/http"
	"time"

	"testing"

	"github.com/stretchr/testify/assert"
)

func TestHTTPHeaders(t *testing.T) {
	h := httpHeaders(map[string]string{
		"address":              "http://x",
		"header:Authorization": "Bearer config",
		"header:x-team":        "infra",
	}, []string{
		"PICKLR_HTTP_HEADER_AUTHORIZATION=Bearer env",
		"PICKLR_HTTP_HEADER_X_API_KEY=k",
		"PICKLR_HTTP_HEADER_=ignored",
		"OTHER=1",
	})
	assert.Equal(t, "Bearer config", h.Get("Authorization"), "configuration wins")
	assert.Equal(t, "k", h.Get("X-Api-Key"))
	assert.Equal(t, "infra", h.Get("X-Team"))
	assert.Len(t, h, 3)
}

func TestHTTPRetryDelay(t *testing.T) {
	b := &httpBackend{retryWaitMin: time.Second, retryWaitMax: 5 * time.Second}
	assert.Equal(t, time.Second, b.retryDelay(0, nil))
	assert.Equal(t, 4*time.Second, b.retryDelay(2, nil))
	assert.Equal(t, 5*time.Second, b.retryDelay(3, nil), "capped")
	assert.Equal(t, 5*time.Second, b.retryDelay(100, nil), "no overflow")

	resp := &http.Response{Header: http.Header{"Retry-After": {"2"}}}
	assert.Equal(t, 2*time.Second, b.retryDelay(0, resp))
	resp.Header.Set("Retry-After", "600")
	assert.Equal(t, 5*time.Second, b.retryDelay(0, resp), "Retry-After capped too")

	assert.True(t, retryable(nil, assert.AnError))
	assert.True(t, retryable(&http.Response{StatusCode: 503}, nil))
	assert.True(t, retryable(&http.Response{StatusCode: 429}, nil))
	assert.False(t, retryable(&http.Response{StatusCode: 423}, nil))
	assert.False(t, retryable(&http.Response{StatusCode: 404}, nil))
}
