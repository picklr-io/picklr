package state

import (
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
