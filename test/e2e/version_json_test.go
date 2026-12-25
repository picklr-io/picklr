package e2e

import (
	"encoding/json"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestVersionJSON checks the machine-readable version output.
func TestVersionJSON(t *testing.T) {
	dir := t.TempDir()
	out := mustRun(t, dir, "version", "--json")
	var v struct {
		Version   string   `json:"version"`
		GoVersion string   `json:"go_version"`
		Platform  string   `json:"platform"`
		Providers []string `json:"providers"`
	}
	require.NoError(t, json.Unmarshal([]byte(out), &v), out)
	assert.NotEmpty(t, v.Version)
	assert.Equal(t, runtime.Version(), v.GoVersion)
	assert.Equal(t, runtime.GOOS+"/"+runtime.GOARCH, v.Platform)
	assert.Equal(t, []string{"archive", "aws", "cloudinit", "dns", "docker", "external", "http", "local", "null", "picklr", "random", "time", "tls"}, v.Providers)

	assert.Contains(t, mustRun(t, dir, "version"), "picklr version "+v.Version+" (")
}
