package cli

import (
	"os"
	"testing"

	"github.com/picklr-io/picklr/internal/ir"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBackendRecord(t *testing.T) {
	dir := t.TempDir()
	s3 := map[string]string{"type": "s3", "bucket": "b", "key": "k"}

	require.NoError(t, recordBackend(dir, s3))
	got, err := readBackendRecord(dir)
	require.NoError(t, err)
	assert.Equal(t, s3, got)

	info, err := os.Stat(backendRecordPath(dir))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())

	// Going back to local state removes the record.
	require.NoError(t, recordBackend(dir, nil))
	assert.NoFileExists(t, backendRecordPath(dir))
	got, err = readBackendRecord(dir)
	require.NoError(t, err)
	assert.Nil(t, got)
}

func TestSameBackend(t *testing.T) {
	assert.True(t, sameBackend(nil, map[string]string{"type": "local"}))
	assert.True(t, sameBackend(nil, map[string]string{"type": "local", "path": ".picklr/state.pkl"}))
	assert.False(t, sameBackend(nil, map[string]string{"type": "local", "path": "other.pkl"}))
	assert.False(t, sameBackend(nil, map[string]string{"type": "s3", "bucket": "b"}))
	assert.True(t, sameBackend(map[string]string{"type": "s3", "bucket": "b"}, map[string]string{"type": "s3", "bucket": "b"}))
	assert.True(t, sameBackend(
		map[string]string{"type": "s3", "bucket": "b", "key": "k", "encrypt": "false"},
		map[string]string{"type": "s3", "bucket": "b", "key": "k", "encrypt": "true", "use_lockfile": "true", "role_arn": "r"}),
		"settings that don't move the state")
	assert.False(t, sameBackend(map[string]string{"type": "s3", "bucket": "b", "key": "k"}, map[string]string{"type": "s3", "bucket": "b", "key": "other"}))
	assert.True(t, sameBackend(map[string]string{"type": "http", "address": "https://x/s"}, map[string]string{"type": "http", "address": "https://x/s", "retry_max": "5"}))
	assert.False(t, sameBackend(map[string]string{"type": "gcs", "bucket": "b", "prefix": "p"}, map[string]string{"type": "http", "address": "https://x/s"}))
}

func TestCheckPush(t *testing.T) {
	empty := &ir.State{}
	cur := &ir.State{Lineage: "a", Serial: 3, Resources: []*ir.ResourceState{{Name: "x"}}}
	assert.NoError(t, checkPush(empty, &ir.State{Lineage: "b", Serial: 1}))
	assert.NoError(t, checkPush(cur, &ir.State{Lineage: "a", Serial: 3}))
	assert.ErrorContains(t, checkPush(cur, &ir.State{Lineage: "a", Serial: 2}), "older")
	assert.ErrorContains(t, checkPush(cur, &ir.State{Lineage: "b", Serial: 9}), "lineage")
}
