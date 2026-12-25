package e2e

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const cloudinitConfig = `amends "picklr:/Config.pkl"
import "picklr:/cloudinit/CloudInit.pkl"
import "picklr:/null/Resource.pkl" as Null

local userData = new CloudInit.Config {
  name = "web"
  parts {
    new { contentType = "text/cloud-config"; content = "#cloud-config\npackages: [nginx]\n" }
    new { content = "#!/bin/sh\necho PACKAGE\n" }
  }
}
data { userData }
resources {
  new Null.Resource { name = "web"; triggers { ["userData"] = userData.output("rendered") } }
}
outputs { ["userData"] = userData.output("rendered") }
`

// TestCloudInitConfig renders user data while planning: gzipped and
// base64-encoded by default, stable, and a changed part replaces the
// resource using it.
func TestCloudInitConfig(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, strings.Replace(cloudinitConfig, "PACKAGE", "one", 1))
	out, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	encoded := strings.TrimSpace(mustRun(t, dir, "output", "--raw", "userData"))
	raw, err := base64.StdEncoding.DecodeString(encoded)
	require.NoError(t, err, encoded)
	zr, err := gzip.NewReader(bytes.NewReader(raw))
	require.NoError(t, err)
	doc, err := io.ReadAll(zr)
	require.NoError(t, err)
	assert.Contains(t, string(doc), "Content-Type: text/cloud-config")
	assert.Contains(t, string(doc), "echo one")

	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes", out)

	writeConfig(t, dir, strings.Replace(cloudinitConfig, "PACKAGE", "two", 1))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "null_resource.web will be replaced", out)
}
