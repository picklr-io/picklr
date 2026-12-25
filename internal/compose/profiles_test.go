package compose

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const profilesCompose = `
name: prof
services:
  web: {image: nginx}
  debug: {image: busybox, profiles: [debug]}
  tools: {image: alpine, profiles: [tools, debug], depends_on: [debug]}
  admin: {image: adminer, profiles: [admin]}
`

func loadProfiles(t *testing.T, profiles ...string) (*Project, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "compose.yaml")
	require.NoError(t, os.WriteFile(path, []byte(profilesCompose), 0o644))
	p, err := LoadFiles([]string{path}, Options{Env: map[string]string{}, Profiles: profiles})
	require.NoError(t, err)
	return p, Render(p, "picklr:/Config.pkl")
}

func TestProfiles(t *testing.T) {
	p, out := loadProfiles(t)
	assert.Equal(t, []string{"prof-web-1"}, names(p.Containers))
	assert.Equal(t, []string{"admin", "debug", "tools"}, p.Skipped)
	assert.Contains(t, out, "// Services left out (no active profile): admin, debug, tools")
	assert.NotContains(t, out, "profiles")

	p, _ = loadProfiles(t, "debug")
	assert.Equal(t, []string{"prof-debug-1", "prof-tools-1", "prof-web-1"}, names(p.Containers))
	assert.Empty(t, p.Warnings)

	p, _ = loadProfiles(t, "tools")
	assert.Equal(t, []string{"prof-tools-1", "prof-web-1"}, names(p.Containers))
	assert.Contains(t, p.Warnings, "services.tools depends on debug, which no active profile enables")

	p, _ = loadProfiles(t, "*")
	assert.Len(t, p.Containers, 4)
	assert.Empty(t, p.Skipped)
}

func TestProfiles_NoneEnabled(t *testing.T) {
	path := filepath.Join(t.TempDir(), "compose.yaml")
	require.NoError(t, os.WriteFile(path, []byte("services:\n  a: {image: x, profiles: [p]}\n"), 0o644))
	_, err := LoadFiles([]string{path}, Options{Env: map[string]string{}})
	assert.ErrorContains(t, err, "no service is enabled")
}
