package e2e

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestExamples_AWS applies, re-plans and destroys every examples/aws-*
// configuration against the AWS emulator. The provider runs in strict decode
// mode, so a schema key the Go config struct doesn't know fails the apply.
func TestExamples_AWS(t *testing.T) {
	endpoint := os.Getenv(awsEndpointEnv)
	if endpoint == "" {
		t.Skipf("set %s to an AWS emulator endpoint to run", awsEndpointEnv)
	}
	t.Setenv("PICKLR_STRICT_DECODE", "1")

	root, err := filepath.Abs(filepath.Join("..", "..", "examples"))
	require.NoError(t, err)
	examples, err := filepath.Glob(filepath.Join(root, "aws-*"))
	require.NoError(t, err)
	require.NotEmpty(t, examples)

	for _, example := range examples {
		t.Run(filepath.Base(example), func(t *testing.T) {
			resetEmulator(t, endpoint)
			dir := t.TempDir()
			copyAssets(t, example, dir)
			// Amend the example to point it at the emulator.
			writeConfig(t, dir, fmt.Sprintf(`amends "file://%s"
aws {
  endpoint = %q
  accessKey = "test"
  secretKey = "test"
}
`, filepath.ToSlash(filepath.Join(example, "main.pkl")), endpoint))

			mustRun(t, dir, "apply", "--auto-approve")
			out := mustRun(t, dir, "plan")
			assert.Contains(t, out, "No changes", "re-plan after apply")
			mustRun(t, dir, "destroy", "--auto-approve")
			out = mustRun(t, dir, "plan")
			assert.NotContains(t, out, "No changes", "everything is planned again after destroy")
		})
	}
}

// resetEmulator clears moto's state between examples, when the endpoint is moto.
func resetEmulator(t *testing.T, endpoint string) {
	t.Helper()
	resp, err := http.Post(strings.TrimSuffix(endpoint, "/")+"/moto-api/reset", "", nil)
	if err == nil {
		resp.Body.Close()
	}
}

// copyAssets copies an example's non-Pkl files (such as Lambda zips), which
// the configuration references relative to the working directory.
func copyAssets(t *testing.T, from, to string) {
	t.Helper()
	entries, err := os.ReadDir(from)
	require.NoError(t, err)
	for _, e := range entries {
		if e.IsDir() || strings.HasSuffix(e.Name(), ".pkl") || strings.HasPrefix(e.Name(), "PklProject") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(from, e.Name()))
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(to, e.Name()), data, 0o644))
	}
}
