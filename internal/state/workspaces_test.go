package state

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWorkspaceFromKey(t *testing.T) {
	tests := []struct {
		key, prefix, ext string
		want             string
		ok               bool
	}{
		{"team/state.dev.pkl", "team/state.", ".pkl", "dev", true},
		{"team/state.pkl", "team/state.", ".pkl", "", false},
		{"team/state.dev.pkl.lock", "team/state.", ".pkl", "", false},
		{"team/state.a/b.pkl", "team/state.", ".pkl", "", false},
		{"team/state.default.pkl", "team/state.", ".pkl", "", false},
		{"state.dev", "state.", "", "dev", true},
		{"state.lock", "state.", "", "", false},
		{"state.dev.lock", "state.", "", "", false},
	}
	for _, tt := range tests {
		got, ok := workspaceFromKey(tt.key, tt.prefix, tt.ext)
		assert.Equal(t, tt.ok, ok, tt.key)
		assert.Equal(t, tt.want, got, tt.key)
	}
}

func TestListWorkspaces_Local(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	names, err := ListWorkspaces(ctx, nil, dir, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"default"}, names, "no .picklr directory yet")
	require.NoError(t, os.MkdirAll(filepath.Join(dir, ".picklr"), 0o755))
	for _, f := range []string{"state.pkl", "state.prod.pkl", "state.dev.pkl", "state.dev.pkl.lock", "backend.json"} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, ".picklr", f), nil, 0o644))
	}
	names, err = ListWorkspaces(ctx, nil, dir, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"default", "dev", "prod"}, names)

	ok, err := WorkspaceExists(ctx, nil, dir, "dev", nil)
	require.NoError(t, err)
	assert.True(t, ok)
	ok, err = WorkspaceExists(ctx, nil, dir, "qa", nil)
	require.NoError(t, err)
	assert.False(t, ok)

	require.NoError(t, DeleteWorkspaceState(ctx, nil, dir, "dev", nil))
	assert.NoFileExists(t, filepath.Join(dir, ".picklr", "state.dev.pkl"))
	assert.Error(t, DeleteWorkspaceState(ctx, nil, dir, "default", nil))

	_, err = ListWorkspaces(ctx, map[string]string{"type": "http", "address": "http://localhost"}, dir, nil)
	assert.ErrorIs(t, err, ErrWorkspacesUnsupported)
}
