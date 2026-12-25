package local

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLocalFileLifecycle(t *testing.T) {
	ctx := context.Background()
	p := New()
	path := filepath.Join(t.TempDir(), "sub", "app.conf")
	cfg := func(content string, mode int) []byte {
		b, _ := json.Marshal(map[string]any{"path": path, "content": content, "mode": mode})
		return b
	}

	plan, err := p.Plan(ctx, &pb.PlanRequest{Type: "local_file", DesiredConfigJson: cfg("a=1\n", 0o600)})
	require.NoError(t, err)
	assert.Equal(t, pb.PlanResponse_CREATE, plan.Action)
	res, err := p.Apply(ctx, &pb.ApplyRequest{Type: "local_file", DesiredConfigJson: cfg("a=1\n", 0o600)})
	require.NoError(t, err)
	b, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "a=1\n", string(b))
	info, _ := os.Stat(path)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	state := res.NewStateJson

	read, err := p.Read(ctx, &pb.ReadRequest{Type: "local_file", CurrentStateJson: state, CurrentInputsJson: cfg("a=1\n", 0o600)})
	require.NoError(t, err)
	assert.True(t, read.Exists)
	assert.Empty(t, read.NewInputsJson, "unchanged")

	plan, err = p.Plan(ctx, &pb.PlanRequest{Type: "local_file", PriorStateJson: state, PriorInputsJson: cfg("a=1\n", 0o600), DesiredConfigJson: cfg("a=2\n", 0o644)})
	require.NoError(t, err)
	assert.Equal(t, pb.PlanResponse_UPDATE, plan.Action)

	// Drift: edited outside Picklr.
	require.NoError(t, os.WriteFile(path, []byte("edited"), 0o600))
	read, err = p.Read(ctx, &pb.ReadRequest{Type: "local_file", CurrentStateJson: state, CurrentInputsJson: cfg("a=1\n", 0o600)})
	require.NoError(t, err)
	assert.JSONEq(t, string(cfg("edited", 0o600)), string(read.NewInputsJson))
	require.NoError(t, os.Chmod(path, 0o644))
	read, err = p.Read(ctx, &pb.ReadRequest{Type: "local_file", CurrentStateJson: state, CurrentInputsJson: cfg("edited", 0o600)})
	require.NoError(t, err)
	assert.JSONEq(t, string(cfg("edited", 0o644)), string(read.NewInputsJson))

	other := filepath.Join(filepath.Dir(path), "other.conf")
	moved, _ := json.Marshal(map[string]any{"path": other, "content": "a=1\n", "mode": 0o600})
	plan, err = p.Plan(ctx, &pb.PlanRequest{Type: "local_file", PriorStateJson: state, PriorInputsJson: cfg("a=1\n", 0o600), DesiredConfigJson: moved})
	require.NoError(t, err)
	assert.Equal(t, pb.PlanResponse_REPLACE, plan.Action)
	assert.Equal(t, []string{"path"}, plan.RequiresReplace)

	_, err = p.Delete(ctx, &pb.DeleteRequest{Type: "local_file", CurrentStateJson: state})
	require.NoError(t, err)
	_, err = os.Stat(path)
	assert.True(t, os.IsNotExist(err))
	read, err = p.Read(ctx, &pb.ReadRequest{Type: "local_file", CurrentStateJson: state})
	require.NoError(t, err)
	assert.False(t, read.Exists)
	_, err = p.Delete(ctx, &pb.DeleteRequest{Type: "local_file", CurrentStateJson: state})
	assert.NoError(t, err, "already gone")
}

func TestLocalFileBinary(t *testing.T) {
	path := filepath.Join(t.TempDir(), "blob")
	cfg, _ := json.Marshal(map[string]any{"path": path, "contentBase64": "AAEC", "mode": 0o644})
	_, err := New().Apply(context.Background(), &pb.ApplyRequest{Type: "local_file", DesiredConfigJson: cfg})
	require.NoError(t, err)
	b, _ := os.ReadFile(path)
	assert.Equal(t, []byte{0, 1, 2}, b)
}

// TestLocalSensitiveFile is handled like local_file.
func TestLocalSensitiveFile(t *testing.T) {
	ctx := context.Background()
	p := New()
	path := filepath.Join(t.TempDir(), "key.pem")
	cfg, _ := json.Marshal(map[string]any{"path": path, "content": "secret", "mode": 0o600})
	res, err := p.Apply(ctx, &pb.ApplyRequest{Type: "local_sensitive_file", DesiredConfigJson: cfg})
	require.NoError(t, err)
	b, _ := os.ReadFile(path)
	assert.Equal(t, "secret", string(b))
	require.NoError(t, os.WriteFile(path, []byte("changed"), 0o600))
	read, err := p.Read(ctx, &pb.ReadRequest{Type: "local_sensitive_file", CurrentStateJson: res.NewStateJson, CurrentInputsJson: cfg})
	require.NoError(t, err)
	assert.Contains(t, string(read.NewInputsJson), "changed", "drift")
	plan, err := p.Plan(ctx, &pb.PlanRequest{Type: "local_sensitive_file", DesiredConfigJson: cfg, PriorInputsJson: read.NewInputsJson, PriorStateJson: res.NewStateJson})
	require.NoError(t, err)
	assert.Equal(t, pb.PlanResponse_UPDATE, plan.Action)
	_, err = p.Delete(ctx, &pb.DeleteRequest{Type: "local_sensitive_file", CurrentStateJson: res.NewStateJson})
	require.NoError(t, err)
	_, err = os.Stat(path)
	assert.True(t, os.IsNotExist(err))
}
