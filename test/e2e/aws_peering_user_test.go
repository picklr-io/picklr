package e2e

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// peeringUserConfig is a peering connection between two VPCs and an IAM
// user: %[1]s is the emulator endpoint, %[2]s the peering DNS options and
// %[3]s the user's path.
const peeringUserConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/EC2.pkl"
import "picklr:/aws/IAM.pkl"

aws {
  region = "us-east-1"
  endpoint = "%[1]s"
  accessKey = "test"
  secretKey = "test"

  vpcs {
    new EC2.Vpc { name = "a"; cidrBlock = "10.0.0.0/16" }
    new EC2.Vpc { name = "b"; cidrBlock = "10.1.0.0/16" }
  }
  vpcPeeringConnections {
    new EC2.VpcPeeringConnection {
      name = "ab"
      vpcId = "ptr://aws:EC2.Vpc/a/id"
      peerVpcId = "ptr://aws:EC2.Vpc/b/id"
      %[2]s
    }
  }
  users {
    new IAM.User { name = "deployer"; path = "%[3]s" }
  }
}
`

// TestPeeringAndUserPath_AWS changes peering DNS options and a user's path in
// place, and checks changes made outside Picklr are drift that apply undoes.
func TestPeeringAndUserPath_AWS(t *testing.T) {
	endpoint := os.Getenv(awsEndpointEnv)
	if endpoint == "" {
		t.Skipf("set %s to an AWS emulator endpoint to run", awsEndpointEnv)
	}
	t.Setenv("PICKLR_STRICT_DECODE", "1")
	resetEmulator(t, endpoint)

	ctx := context.Background()
	cfg, err := config.LoadDefaultConfig(ctx, config.WithRegion("us-east-1"), config.WithBaseEndpoint(endpoint),
		config.WithCredentialsProvider(credentials.NewStaticCredentialsProvider("test", "test", "")))
	require.NoError(t, err)
	ec2Client := ec2.NewFromConfig(cfg)
	iamClient := iam.NewFromConfig(cfg)
	peering := func() ec2types.VpcPeeringConnection {
		out, err := ec2Client.DescribeVpcPeeringConnections(ctx, &ec2.DescribeVpcPeeringConnectionsInput{})
		require.NoError(t, err)
		require.Len(t, out.VpcPeeringConnections, 1)
		return out.VpcPeeringConnections[0]
	}
	dns := func(pc ec2types.VpcPeeringConnection) (bool, bool) {
		return aws.ToBool(pc.RequesterVpcInfo.PeeringOptions.AllowDnsResolutionFromRemoteVpc),
			aws.ToBool(pc.AccepterVpcInfo.PeeringOptions.AllowDnsResolutionFromRemoteVpc)
	}
	userPath := func() string {
		out, err := iamClient.GetUser(ctx, &iam.GetUserInput{UserName: aws.String("deployer")})
		require.NoError(t, err)
		return aws.ToString(out.User.Path)
	}

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(peeringUserConfig, endpoint, `requesterAllowRemoteVpcDnsResolution = true`, "/ci/"))
	mustRun(t, dir, "apply", "--auto-approve")
	t.Cleanup(func() { _, _ = run(t, dir, "destroy", "--auto-approve") })
	id := aws.ToString(peering().VpcPeeringConnectionId)
	req, acc := dns(peering())
	assert.True(t, req)
	assert.False(t, acc)
	out := mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	assert.NotContains(t, out, "ERROR")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// New options and a new path update both in place.
	writeConfig(t, dir, fmt.Sprintf(peeringUserConfig, endpoint, `requesterAllowRemoteVpcDnsResolution = false
      accepterAllowRemoteVpcDnsResolution = true`, "/release/"))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "aws:EC2.VpcPeeringConnection.ab will be updated in-place")
	assert.Contains(t, out, "aws:IAM.User.deployer will be updated in-place")
	assert.NotContains(t, out, "will be replaced")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 2 changed, 0 destroyed")
	pc := peering()
	assert.Equal(t, id, aws.ToString(pc.VpcPeeringConnectionId), "same peering connection")
	req, acc = dns(pc)
	assert.False(t, req)
	assert.True(t, acc)
	assert.Equal(t, "/release/", userPath())
	out = mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// Changes made outside Picklr are drift, and apply restores them.
	_, err = ec2Client.ModifyVpcPeeringConnectionOptions(ctx, &ec2.ModifyVpcPeeringConnectionOptionsInput{VpcPeeringConnectionId: aws.String(id),
		AccepterPeeringConnectionOptions: &ec2types.PeeringConnectionOptionsRequest{AllowDnsResolutionFromRemoteVpc: aws.Bool(false)}})
	require.NoError(t, err)
	_, err = iamClient.UpdateUser(ctx, &iam.UpdateUserInput{UserName: aws.String("deployer"), NewPath: aws.String("/")})
	require.NoError(t, err)
	out = mustRun(t, dir, "refresh")
	assert.Contains(t, out, "aws:EC2.VpcPeeringConnection.ab: DRIFTED")
	assert.Contains(t, out, "aws:IAM.User.deployer: DRIFTED")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 2 changed, 0 destroyed")
	_, acc = dns(peering())
	assert.True(t, acc)
	assert.Equal(t, "/release/", userPath())
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")
}
