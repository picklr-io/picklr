package compose

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestServiceEnv(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "env"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "env", "common.env"), []byte("A=from-file\nB=from-file\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".env"), []byte("DOTENV_ONLY=dot\n"), 0o644))
	main := filepath.Join(dir, "compose.yaml")
	require.NoError(t, os.WriteFile(main, []byte(`
services:
  list:
    image: x
    env_file: [env/common.env, {path: env/missing.env, required: false}]
    environment: [B=override, TOKEN, DOTENV_ONLY, UNSET]
  map:
    image: x
    env_file: env/gone.env
    environment: {TOKEN: , EMPTY: "", N: 1}
`), 0o644))
	p, err := LoadFiles([]string{main}, Options{Project: "e", Env: map[string]string{"TOKEN": "s3cret"}})
	require.NoError(t, err)
	out := Render(p, "picklr:/Config.pkl")
	list := out[strings.Index(out, `["e-list-1"]`):strings.Index(out, `["e-map-1"]`)]
	for _, want := range []string{`["A"] = "from-file"`, `["B"] = "override"`, `["TOKEN"] = "s3cret"`, `["DOTENV_ONLY"] = "dot"`} {
		assert.Contains(t, list, want)
	}
	assert.NotContains(t, list, "UNSET")
	mapped := out[strings.Index(out, `["e-map-1"]`):]
	for _, want := range []string{`["TOKEN"] = "s3cret"`, `["EMPTY"] = ""`, `["N"] = "1"`} {
		assert.Contains(t, mapped, want)
	}
	warnings := strings.Join(p.Warnings, "\n")
	assert.Contains(t, warnings, "services.list.environment UNSET takes its value from the shell")
	assert.Contains(t, warnings, "services.map.env_file env/gone.env could not be read")
	assert.NotContains(t, warnings, "missing.env", "an optional env file may be missing")
}
