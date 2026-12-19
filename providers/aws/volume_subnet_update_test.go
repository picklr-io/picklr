package aws

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

func TestPlanVolumeGrowsInPlaceButShrinkReplaces(t *testing.T) {
	plan := func(prior, desired string) *pb.PlanResponse {
		resp, err := planByAttributes(&pb.PlanRequest{Type: "aws:EC2.Volume",
			PriorInputsJson: []byte(prior), DesiredConfigJson: []byte(desired)})
		require.NoError(t, err)
		return resp
	}
	resp := plan(`{"size":8,"volume_type":"gp3","tags":{"a":"1"}}`, `{"size":16,"volume_type":"gp2","tags":{"a":"2"}}`)
	assert.Equal(t, pb.PlanResponse_UPDATE, resp.Action)

	resp = plan(`{"size":16,"volume_type":"gp3"}`, `{"size":8,"volume_type":"gp3"}`)
	assert.Equal(t, pb.PlanResponse_REPLACE, resp.Action)
	assert.Equal(t, []string{"size"}, resp.RequiresReplace)

	resp = plan(`{"size":16,"availability_zone":"a"}`, `{"size":32,"availability_zone":"b"}`)
	assert.Equal(t, pb.PlanResponse_REPLACE, resp.Action)
	assert.Equal(t, []string{"availability_zone"}, resp.RequiresReplace)
}
