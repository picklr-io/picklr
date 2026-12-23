package engine

import (
	"testing"

	"github.com/picklr-io/picklr/internal/ir"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func moveState() *ir.State {
	return &ir.State{Resources: []*ir.ResourceState{
		{Type: "aws:EC2.Vpc", Name: "main", Outputs: map[string]any{"id": "vpc-1"}},
		{Type: "aws:EC2.Subnet", Name: "a", Dependencies: []string{"aws:EC2.Vpc.main"},
			Inputs: map[string]any{"vpc_id": "ptr://aws:EC2.Vpc/main/id", "tags": map[string]any{"x": []any{"ptr://aws:EC2.Vpc/main/arn"}}}},
		{Type: "aws:EC2.Subnet", Name: "b", Inputs: map[string]any{"vpc_id": "ptr://aws:EC2.Vpc/mainline/id"}},
	}}
}

func TestMoveResource(t *testing.T) {
	s := moveState()
	found, err := MoveResource(s, "aws:EC2.Vpc.main", "aws:EC2.Vpc.core")
	require.NoError(t, err)
	assert.True(t, found)
	assert.Equal(t, "aws:EC2.Vpc.core", s.Resources[0].Address())
	assert.Equal(t, "vpc-1", s.Resources[0].Outputs["id"], "the real resource is kept")
	assert.Equal(t, []string{"aws:EC2.Vpc.core"}, s.Resources[1].Dependencies)
	assert.Equal(t, "ptr://aws:EC2.Vpc/core/id", s.Resources[1].Inputs["vpc_id"])
	assert.Equal(t, []any{"ptr://aws:EC2.Vpc/core/arn"}, s.Resources[1].Inputs["tags"].(map[string]any)["x"])
	assert.Equal(t, "ptr://aws:EC2.Vpc/mainline/id", s.Resources[2].Inputs["vpc_id"], "other resources' references are left alone")

	found, err = MoveResource(s, "aws:EC2.Vpc.main", "aws:EC2.Vpc.other")
	require.NoError(t, err)
	assert.False(t, found, "a source that's gone is skipped")

	_, err = MoveResource(moveState(), "aws:EC2.Subnet.a", "aws:EC2.Subnet.b")
	assert.ErrorContains(t, err, "already in state")
	found, err = MoveResource(moveState(), "aws:EC2.Subnet.gone", "aws:EC2.Subnet.b")
	require.NoError(t, err, "a move already made is skipped though its destination is taken")
	assert.False(t, found)
	_, err = MoveResource(moveState(), "aws:EC2.Vpc.main", "aws:EC2.Vpc")
	assert.ErrorContains(t, err, "invalid resource address")
}
