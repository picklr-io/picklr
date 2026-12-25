package time

import (
	"context"
	"encoding/json"
	"testing"
	gotime "time"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRotating(t *testing.T) {
	ctx := context.Background()
	now := gotime.Date(2026, 12, 25, 12, 0, 0, 0, gotime.UTC)
	p := fixedProvider(now)
	cfg := []byte(`{"rotationDays":1,"rotationHours":2}`)
	res, err := p.Apply(ctx, &pb.ApplyRequest{Type: "time_rotating", DesiredConfigJson: cfg})
	require.NoError(t, err)
	var st RotatingState
	require.NoError(t, json.Unmarshal(res.NewStateJson, &st))
	assert.Equal(t, "2026-12-25T12:00:00Z", st.RFC3339)
	assert.Equal(t, "2026-12-26T14:00:00Z", st.RotationRFC3339)

	plan, err := p.Plan(ctx, &pb.PlanRequest{Type: "time_rotating", DesiredConfigJson: cfg, PriorInputsJson: cfg, PriorStateJson: res.NewStateJson})
	require.NoError(t, err)
	assert.Equal(t, pb.PlanResponse_NOOP, plan.Action)

	// A new period moves the rotation in place, from the recorded time.
	longer := []byte(`{"rotationDays":3}`)
	plan, err = p.Plan(ctx, &pb.PlanRequest{Type: "time_rotating", DesiredConfigJson: longer, PriorInputsJson: cfg, PriorStateJson: res.NewStateJson})
	require.NoError(t, err)
	assert.Equal(t, pb.PlanResponse_UPDATE, plan.Action)
	p.now = func() gotime.Time { return now.Add(gotime.Hour) }
	upd, err := p.Apply(ctx, &pb.ApplyRequest{Type: "time_rotating", DesiredConfigJson: longer, PriorStateJson: res.NewStateJson})
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(upd.NewStateJson, &st))
	assert.Equal(t, "2026-12-25T12:00:00Z", st.RFC3339)
	assert.Equal(t, "2026-12-28T12:00:00Z", st.RotationRFC3339)

	// Once the rotation time passes, it is replaced.
	p.now = func() gotime.Time { return now.Add(72 * gotime.Hour) }
	plan, err = p.Plan(ctx, &pb.PlanRequest{Type: "time_rotating", DesiredConfigJson: longer, PriorInputsJson: longer, PriorStateJson: upd.NewStateJson})
	require.NoError(t, err)
	assert.Equal(t, pb.PlanResponse_REPLACE, plan.Action)
	assert.Equal(t, []string{"rotation"}, plan.RequiresReplace)
	assert.True(t, p.AlwaysPlan("time_rotating"))
	assert.False(t, p.AlwaysPlan("time_static"))

	_, err = p.Apply(ctx, &pb.ApplyRequest{Type: "time_rotating", DesiredConfigJson: []byte(`{}`)})
	assert.ErrorContains(t, err, "set rotationDays")
	res, err = p.Apply(ctx, &pb.ApplyRequest{Type: "time_rotating", DesiredConfigJson: []byte(`{"rotationRfc3339":"2027-01-01T00:00:00Z"}`)})
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(res.NewStateJson, &st))
	assert.Equal(t, "2027-01-01T00:00:00Z", st.RotationRFC3339)
}
