package time

import (
	"context"
	"testing"
	gotime "time"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSleep(t *testing.T) {
	ctx := context.Background()
	p := New()
	cfg := []byte(`{"createDuration":"200ms","destroyDuration":"150ms"}`)
	start := gotime.Now()
	res, err := p.Apply(ctx, &pb.ApplyRequest{Type: "time_sleep", DesiredConfigJson: cfg})
	require.NoError(t, err)
	assert.GreaterOrEqual(t, gotime.Since(start), 200*gotime.Millisecond)
	assert.JSONEq(t, `{"create_duration":"200ms","destroy_duration":"150ms"}`, string(res.NewStateJson))

	// Changing the durations updates in place, without waiting.
	longer := []byte(`{"createDuration":"1h","destroyDuration":"150ms"}`)
	plan, err := p.Plan(ctx, &pb.PlanRequest{Type: "time_sleep", DesiredConfigJson: longer, PriorInputsJson: cfg, PriorStateJson: res.NewStateJson})
	require.NoError(t, err)
	assert.Equal(t, pb.PlanResponse_UPDATE, plan.Action)
	start = gotime.Now()
	_, err = p.Apply(ctx, &pb.ApplyRequest{Type: "time_sleep", DesiredConfigJson: longer, PriorStateJson: res.NewStateJson})
	require.NoError(t, err)
	assert.Less(t, gotime.Since(start), 100*gotime.Millisecond)

	start = gotime.Now()
	_, err = p.Delete(ctx, &pb.DeleteRequest{Type: "time_sleep", CurrentStateJson: res.NewStateJson})
	require.NoError(t, err)
	assert.GreaterOrEqual(t, gotime.Since(start), 150*gotime.Millisecond)

	cctx, cancel := context.WithTimeout(ctx, 50*gotime.Millisecond)
	defer cancel()
	_, err = p.Apply(cctx, &pb.ApplyRequest{Type: "time_sleep", DesiredConfigJson: longer})
	assert.ErrorContains(t, err, "wait interrupted")
	var perm interface{ Permanent() bool }
	require.ErrorAs(t, err, &perm)
	assert.True(t, perm.Permanent())
}
