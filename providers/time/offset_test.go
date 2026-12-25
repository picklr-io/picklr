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

func TestOffset(t *testing.T) {
	ctx := context.Background()
	now := gotime.Date(2026, 12, 25, 12, 0, 30, 500, gotime.UTC)
	p := fixedProvider(now)
	cfg := []byte(`{"offsetYears":1,"offsetDays":-1,"offsetHours":2}`)
	res, err := p.Apply(ctx, &pb.ApplyRequest{Type: "time_offset", DesiredConfigJson: cfg})
	require.NoError(t, err)
	var st OffsetState
	require.NoError(t, json.Unmarshal(res.NewStateJson, &st))
	assert.Equal(t, "2026-12-25T12:00:30Z", st.BaseRFC3339)
	assert.Equal(t, "2027-12-24T14:00:30Z", st.RFC3339)
	assert.Equal(t, 2027, st.Year)

	// New offsets update in place, from the recorded base.
	shorter := []byte(`{"offsetMonths":1}`)
	plan, err := p.Plan(ctx, &pb.PlanRequest{Type: "time_offset", DesiredConfigJson: shorter, PriorInputsJson: cfg, PriorStateJson: res.NewStateJson})
	require.NoError(t, err)
	assert.Equal(t, pb.PlanResponse_UPDATE, plan.Action)
	p.now = func() gotime.Time { return now.Add(48 * gotime.Hour) }
	upd, err := p.Apply(ctx, &pb.ApplyRequest{Type: "time_offset", DesiredConfigJson: shorter, PriorStateJson: res.NewStateJson})
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(upd.NewStateJson, &st))
	assert.Equal(t, "2026-12-25T12:00:30Z", st.BaseRFC3339)
	assert.Equal(t, "2027-01-25T12:00:30Z", st.RFC3339)

	// A new base replaces it.
	based := []byte(`{"baseRfc3339":"2030-01-01T00:00:00Z","offsetMonths":1}`)
	plan, err = p.Plan(ctx, &pb.PlanRequest{Type: "time_offset", DesiredConfigJson: based, PriorInputsJson: shorter, PriorStateJson: upd.NewStateJson})
	require.NoError(t, err)
	assert.Equal(t, pb.PlanResponse_REPLACE, plan.Action)
	res, err = p.Apply(ctx, &pb.ApplyRequest{Type: "time_offset", DesiredConfigJson: based})
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(res.NewStateJson, &st))
	assert.Equal(t, "2030-02-01T00:00:00Z", st.RFC3339)

	_, err = p.Apply(ctx, &pb.ApplyRequest{Type: "time_offset", DesiredConfigJson: []byte(`{"baseRfc3339":"soon"}`)})
	assert.Error(t, err)
}
