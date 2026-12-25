package e2e

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestHTTPDecode references fields of a decoded JSON response.
func TestHTTPDecode(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"tag_name":"v1.4.0","assets":[{"name":"linux.tar.gz","size":1024}]}`))
	}))
	defer srv.Close()

	dir := t.TempDir()
	writeConfig(t, dir, `amends "picklr:/Config.pkl"
import "picklr:/http/Http.pkl"

local release = new Http.Request { name = "release"; url = "`+srv.URL+`/latest"; decode = "json" }
data { release }
outputs {
  ["tag"] = release.output("decoded.tag_name")
  ["asset"] = release.output("decoded.assets[0].name")
}
`)
	out, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	assert.Equal(t, "v1.4.0", mustRun(t, dir, "output", "--raw", "tag"))
	assert.Equal(t, "linux.tar.gz", mustRun(t, dir, "output", "--raw", "asset"))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes", out)
}
