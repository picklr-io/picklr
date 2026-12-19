package state

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWorkspaceKey(t *testing.T) {
	assert.Equal(t, "picklr/state.pkl", WorkspaceKey("picklr/state.pkl", "default"))
	assert.Equal(t, "picklr/state.pkl", WorkspaceKey("picklr/state.pkl", ""))
	assert.Equal(t, "picklr/state.dev.pkl", WorkspaceKey("picklr/state.pkl", "dev"))
	assert.Equal(t, "state.dev", WorkspaceKey("state", "dev"))
}

func TestOpenLocal(t *testing.T) {
	dir := t.TempDir()

	b, err := Open(nil, dir, "default", nil)
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(dir, ".picklr", "state.pkl"), b.(*Manager).path)

	b, err = Open(map[string]string{"type": "local", "path": "infra/state.pkl"}, dir, "dev", nil)
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(dir, "infra", "state.dev.pkl"), b.(*Manager).path)
}

func TestOpenS3UsesWorkspaceKey(t *testing.T) {
	t.Setenv("AWS_ACCESS_KEY_ID", "test")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "test")
	b, err := Open(map[string]string{"type": "s3", "bucket": "b", "key": "team/state.pkl"}, t.TempDir(), "dev", nil)
	require.NoError(t, err)
	assert.Equal(t, "team/state.dev.pkl", b.(*s3Backend).key)
}

func TestOpenUnknownBackend(t *testing.T) {
	_, err := Open(map[string]string{"type": "ftp"}, t.TempDir(), "default", nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unknown backend type")
}
