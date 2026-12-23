package aws

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestGatewayVpcDrift(t *testing.T) {
	ref := map[string]any{"vpc_id": "ptr://aws:EC2.Vpc/main/id"}
	state := map[string]any{"vpcId": "vpc-1"}
	assert.Empty(t, gatewayVpcDrift("vpc-1", state, ref, "vpcId"))
	assert.Equal(t, map[string]any{"vpc_id": "vpc-2"}, gatewayVpcDrift("vpc-2", state, ref, "vpcId"))
	assert.Equal(t, map[string]any{"vpc_id": nil}, gatewayVpcDrift("", state, ref, "vpcId"))

	literal := map[string]any{"vpc_id": "vpc-1"}
	assert.Empty(t, gatewayVpcDrift("vpc-1", nil, literal, "vpcId"))
	assert.Empty(t, gatewayVpcDrift("", nil, map[string]any{"vpc_id": nil}, "vpcId"))
}
