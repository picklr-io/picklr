package docker

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestContextHash(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) {
		path := filepath.Join(dir, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
	}
	write("Dockerfile", "FROM alpine\n")
	write("src/app.txt", "v1")
	write("logs/today.log", "noise")
	write(".dockerignore", "logs\n*.tmp\n")

	first, err := contextHash(dir)
	require.NoError(t, err)

	write("logs/today.log", "more noise")
	write("scratch.tmp", "x")
	later := time.Now().Add(time.Hour)
	require.NoError(t, os.Chtimes(filepath.Join(dir, "src/app.txt"), later, later))
	same, err := contextHash(dir)
	require.NoError(t, err)
	assert.Equal(t, first, same, "ignored files and file times don't count")

	write("src/app.txt", "v2")
	changed, err := contextHash(dir)
	require.NoError(t, err)
	assert.NotEqual(t, first, changed)

	write("src/new.txt", "")
	added, err := contextHash(dir)
	require.NoError(t, err)
	assert.NotEqual(t, changed, added, "a new empty file counts")
}

func TestContextChanged(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte("FROM alpine\n"), 0o644))
	hash, err := contextHash(dir)
	require.NoError(t, err)
	desired := []byte(`{"name":"x","buildContext":"` + dir + `"}`)

	changed, err := contextChanged([]byte(`{"id":"sha256:1","context_hash":"`+hash+`"}`), desired)
	require.NoError(t, err)
	assert.False(t, changed)
	changed, err = contextChanged([]byte(`{"id":"sha256:1","context_hash":"old"}`), desired)
	require.NoError(t, err)
	assert.True(t, changed)
	changed, err = contextChanged([]byte(`{"id":"sha256:1"}`), desired)
	require.NoError(t, err)
	assert.False(t, changed, "state without a hash")
}

func TestParsePlatform(t *testing.T) {
	p, err := parsePlatform("linux/arm64/v8")
	require.NoError(t, err)
	assert.Equal(t, "linux", p.OS)
	assert.Equal(t, "arm64", p.Architecture)
	assert.Equal(t, "v8", p.Variant)
	_, err = parsePlatform("linux")
	assert.Error(t, err)
}
