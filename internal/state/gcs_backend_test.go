package state

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOpenGCS(t *testing.T) {
	b, err := Open(map[string]string{"type": "gcs", "bucket": "b", "prefix": "team/", "endpoint": "http://localhost:4443/"}, t.TempDir(), "dev", nil)
	require.NoError(t, err)
	g := b.(*gcsBackend)
	assert.Equal(t, "team/state.dev.pkl", g.object)
	assert.Equal(t, "http://localhost:4443", g.endpoint)
	assert.Equal(t, "http://localhost:4443/storage/v1/b/b/o/team%2Fstate.dev.pkl", g.objectURL(g.object))

	t.Setenv("STORAGE_EMULATOR_HOST", "localhost:9000")
	b, err = Open(map[string]string{"type": "gcs", "bucket": "b"}, t.TempDir(), "default", nil)
	require.NoError(t, err)
	g = b.(*gcsBackend)
	assert.Equal(t, "picklr/state.pkl", g.object)
	assert.Equal(t, "http://localhost:9000", g.endpoint)

	_, err = Open(map[string]string{"type": "gcs"}, t.TempDir(), "default", nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "bucket")
}
