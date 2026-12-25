package local

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLocalCommand(t *testing.T) {
	ctx := context.Background()
	p := New()
	dir := t.TempDir()
	marker := filepath.Join(dir, "destroyed")
	cfg, _ := json.Marshal(map[string]any{
		"command":        []string{"sh", "-c", "pwd; echo \"$GREETING\""},
		"environment":    map[string]string{"GREETING": "hello"},
		"workingDir":     dir,
		"destroyCommand": []string{"touch", marker},
	})
	res, err := p.Apply(ctx, &pb.ApplyRequest{Type: "local_command", DesiredConfigJson: cfg})
	require.NoError(t, err)
	var st CommandState
	require.NoError(t, json.Unmarshal(res.NewStateJson, &st))
	real, _ := filepath.EvalSymlinks(dir)
	assert.Contains(t, []string{dir + "\nhello", real + "\nhello"}, st.Stdout)

	_, err = p.Delete(ctx, &pb.DeleteRequest{Type: "local_command", CurrentStateJson: res.NewStateJson})
	require.NoError(t, err)
	_, err = os.Stat(marker)
	assert.NoError(t, err, "the destroy command ran")
}

func TestLocalCommandFailures(t *testing.T) {
	ctx := context.Background()
	apply := func(cfg map[string]any) error {
		b, _ := json.Marshal(cfg)
		_, err := New().Apply(ctx, &pb.ApplyRequest{Type: "local_command", DesiredConfigJson: b})
		return err
	}
	err := apply(map[string]any{"command": []string{"sh", "-c", "echo connection refused >&2; exit 4"}})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "exited with code 4\n  connection refused")
	var permanent interface{ Permanent() bool }
	assert.True(t, errors.As(err, &permanent) && permanent.Permanent(), "never retried")

	err = apply(map[string]any{"command": []string{"sleep", "5"}, "runTimeout": "100ms"})
	assert.ErrorContains(t, err, "still running after 100ms")
	err = apply(map[string]any{"command": []string{"/nonexistent/picklr"}})
	assert.ErrorContains(t, err, "/nonexistent/picklr")
}

func TestLocalCommandPlan(t *testing.T) {
	ctx := context.Background()
	prior := []byte(`{"command":["true"],"destroyCommand":["true"]}`)
	plan, err := New().Plan(ctx, &pb.PlanRequest{Type: "local_command", PriorStateJson: []byte(`{}`), PriorInputsJson: prior, DesiredConfigJson: []byte(`{"command":["true"],"destroyCommand":["false"]}`)})
	require.NoError(t, err)
	assert.Equal(t, pb.PlanResponse_UPDATE, plan.Action)
	plan, err = New().Plan(ctx, &pb.PlanRequest{Type: "local_command", PriorStateJson: []byte(`{}`), PriorInputsJson: prior, DesiredConfigJson: []byte(`{"command":["true"],"destroyCommand":["true"],"triggers":{"v":"2"}}`)})
	require.NoError(t, err)
	assert.Equal(t, pb.PlanResponse_REPLACE, plan.Action)
}
