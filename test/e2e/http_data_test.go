package e2e

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestHTTPData requests a URL while planning: a changed response shows in
// the next plan, and an unexpected status fails it.
func TestHTTPData(t *testing.T) {
	var version atomic.Value
	version.Store("1.4.2")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Accept") != "text/plain" {
			http.Error(w, "want text/plain", http.StatusNotAcceptable)
			return
		}
		if r.URL.Path != "/version" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(version.Load().(string)))
	}))
	defer srv.Close()

	dir := t.TempDir()
	config := func(path string) string {
		return fmt.Sprintf(`amends "picklr:/Config.pkl"
import "picklr:/http/Http.pkl"
import "picklr:/null/Resource.pkl" as Null

local latest = new Http.Request {
  name = "latest"
  url = "%s%s"
  requestHeaders { ["Accept"] = "text/plain" }
}
data { latest }
resources {
  new Null.Resource { name = "app"; triggers { ["version"] = latest.output("response_body") } }
}
outputs {
  ["version"] = latest.output("response_body")
  ["status"] = latest.output("status_code")
}
`, srv.URL, path)
	}
	writeConfig(t, dir, config("/version"))
	out, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	assert.Equal(t, "1.4.2", mustRun(t, dir, "output", "version", "--raw"))
	assert.Contains(t, mustRun(t, dir, "output", "status", "--raw"), "200")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes", out)

	version.Store("1.5.0")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "null_resource.app will be replaced", out)
	assert.Contains(t, out, "1.5.0", out)

	writeConfig(t, dir, config("/missing"))
	out, err = run(t, dir, "plan")
	require.Error(t, err, out)
	assert.Contains(t, out, "404 Not Found, expected 200", out)
}
