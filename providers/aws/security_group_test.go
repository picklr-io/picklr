package aws

import (
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/stretchr/testify/assert"
)

func TestSecurityGroupPermissions(t *testing.T) {
	prior := rulePermissions([]SecurityGroupRule{
		{FromPort: 22, ToPort: 22, Protocol: "tcp", CidrBlocks: []string{"10.0.0.0/8", "192.168.0.0/16"}},
	})
	desired := rulePermissions([]SecurityGroupRule{
		{FromPort: 22, ToPort: 22, Protocol: "TCP", CidrBlocks: []string{"10.0.0.0/8"}},
		{FromPort: 80, ToPort: 80, Protocol: "tcp", CidrBlocks: []string{"0.0.0.0/0"}},
	})
	assert.Equal(t, []sgPermission{{"tcp", 80, 80, "0.0.0.0/0"}}, minus(desired, prior))
	assert.Equal(t, []sgPermission{{"tcp", 22, 22, "192.168.0.0/16"}}, minus(prior, desired))

	// Unset egress is the AWS default; all-traffic rules ignore ports.
	assert.True(t, samePermissions(egressPermissions(nil), rulePermissions([]SecurityGroupRule{
		{FromPort: -1, ToPort: -1, Protocol: "all", CidrBlocks: []string{"0.0.0.0/0"}},
	})))
	assert.Empty(t, egressPermissions([]SecurityGroupRule{}))

	live := livePermissions([]ec2types.IpPermission{
		{IpProtocol: aws.String("tcp"), FromPort: aws.Int32(22), ToPort: aws.Int32(22),
			IpRanges: []ec2types.IpRange{{CidrIp: aws.String("192.168.0.0/16")}, {CidrIp: aws.String("10.0.0.0/8")}}},
	})
	assert.True(t, samePermissions(prior, live))
	assert.Equal(t, []any{map[string]any{"fromPort": int32(22), "toPort": int32(22), "protocol": "tcp",
		"cidrBlocks": []string{"10.0.0.0/8", "192.168.0.0/16"}}}, permissionRules(live))

	perms := ipPermissions([]sgPermission{defaultEgress})
	assert.Nil(t, perms[0].FromPort)
}
