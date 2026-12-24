package state

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/picklr-io/picklr/internal/eval"
	"github.com/picklr-io/picklr/internal/ir"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestEncryptedStateReadInMemory checks that reading encrypted state leaves
// no decrypted copy on disk: it works in a directory nothing can be written
// to, and leaves the directory as it was.
func TestEncryptedStateReadInMemory(t *testing.T) {
	if _, err := exec.LookPath("pkl"); err != nil {
		t.Skip("pkl not installed")
	}
	t.Setenv(EncryptionKeyEnvVar, "a passphrase for this test only!")
	dir := t.TempDir()
	path := filepath.Join(dir, "state.pkl")
	mgr := NewManager(path, eval.NewEvaluator(dir))
	ctx := context.Background()
	require.NoError(t, mgr.Write(ctx, &ir.State{Version: 1, Serial: 4, Lineage: "l", Resources: []*ir.ResourceState{
		{Type: "null_resource", Name: "db", Provider: "null", Inputs: map[string]any{"password": "hunter2"}},
	}}))
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	require.True(t, IsEncrypted(raw))
	assert.NotContains(t, string(raw), "hunter2")

	require.NoError(t, os.Chmod(dir, 0o500))
	t.Cleanup(func() { os.Chmod(dir, 0o700) })
	st, err := mgr.Read(ctx)
	require.NoError(t, err)
	assert.Equal(t, 4, st.Serial)
	require.Len(t, st.Resources, 1)
	assert.Equal(t, "hunter2", st.Resources[0].Inputs["password"])

	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Len(t, entries, 1, "only the encrypted state is in the directory")

	// Remote states are parsed from memory too.
	st, err = loadStateBytes(ctx, eval.NewEvaluator(dir), raw)
	require.NoError(t, err)
	assert.Equal(t, 4, st.Serial)
}
