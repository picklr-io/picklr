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

func fixedProvider(t gotime.Time) *Provider {
	p := New()
	p.now = func() gotime.Time { return t }
	return p
}

func TestStatic(t *testing.T) {
	ctx := context.Background()
	now := gotime.Date(2026, 12, 25, 9, 30, 15, 500, gotime.FixedZone("x", 3600))
	p := fixedProvider(now)
	res, err := p.Apply(ctx, &pb.ApplyRequest{Type: "time_static", DesiredConfigJson: []byte(`{}`)})
	require.NoError(t, err)
	var ts Timestamp
	require.NoError(t, json.Unmarshal(res.NewStateJson, &ts))
	assert.Equal(t, Timestamp{RFC3339: "2026-12-25T08:30:15Z", Unix: now.Unix(), Year: 2026, Month: 12, Day: 25, Hour: 8, Minute: 30, Second: 15}, ts)

	res, err = p.Apply(ctx, &pb.ApplyRequest{Type: "time_static", DesiredConfigJson: []byte(`{"rfc3339":"2020-02-29T23:59:59+02:00"}`)})
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(res.NewStateJson, &ts))
	assert.Equal(t, "2020-02-29T21:59:59Z", ts.RFC3339)

	_, err = p.Apply(ctx, &pb.ApplyRequest{Type: "time_static", DesiredConfigJson: []byte(`{"rfc3339":"yesterday"}`)})
	assert.ErrorContains(t, err, "not an RFC 3339 time")

	plan, err := p.Plan(ctx, &pb.PlanRequest{Type: "time_static", DesiredConfigJson: []byte(`{"triggers":{"a":"2"}}`), PriorInputsJson: []byte(`{"triggers":{"a":"1"}}`), PriorStateJson: res.NewStateJson})
	require.NoError(t, err)
	assert.Equal(t, pb.PlanResponse_REPLACE, plan.Action)
}
