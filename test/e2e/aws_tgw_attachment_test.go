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
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// tgwAttachmentConfig is a VPC attached to a transit gateway: %[1]s is the
// emulator endpoint, %[2]s the attachment's subnets and %[3]s its options.
const tgwAttachmentConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/EC2.pkl"

aws {
  region = "us-east-1"
  endpoint = "%[1]s"
  accessKey = "test"
  secretKey = "test"

  vpcs {
    new EC2.Vpc { name = "main"; cidrBlock = "10.0.0.0/16" }
  }
  subnets {
    new EC2.Subnet { name = "a"; vpcId = "ptr://aws:EC2.Vpc/main/id"; cidrBlock = "10.0.1.0/24"; availabilityZone = "us-east-1a" }
    new EC2.Subnet { name = "b"; vpcId = "ptr://aws:EC2.Vpc/main/id"; cidrBlock = "10.0.2.0/24"; availabilityZone = "us-east-1b" }
  }
  transitGateways {
    new EC2.TransitGateway { name = "hub" }
  }
  transitGatewayAttachments {
    new EC2.TransitGatewayAttachment {
      name = "main"
      transitGatewayId = "ptr://aws:EC2.TransitGateway/hub/id"
      vpcId = "ptr://aws:EC2.Vpc/main/id"
      subnetIds { %[2]s }
      %[3]s
    }
  }
}
`

// TestTransitGatewayAttachment_AWS changes an attachment's subnets and
// options in place, and checks changes made outside Picklr are drift that
// apply undoes.
func TestTransitGatewayAttachment_AWS(t *testing.T) {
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
	client := ec2.NewFromConfig(cfg)
	attachment := func() ec2types.TransitGatewayVpcAttachment {
		out, err := client.DescribeTransitGatewayVpcAttachments(ctx, &ec2.DescribeTransitGatewayVpcAttachmentsInput{})
		require.NoError(t, err)
		var live []ec2types.TransitGatewayVpcAttachment
		for _, a := range out.TransitGatewayVpcAttachments {
			if a.State != ec2types.TransitGatewayAttachmentStateDeleted {
				live = append(live, a)
			}
		}
		require.Len(t, live, 1)
		return live[0]
	}
	subnet := func(name string) string {
		out, err := client.DescribeSubnets(ctx, &ec2.DescribeSubnetsInput{Filters: []ec2types.Filter{{Name: aws.String("cidr-block"), Values: []string{name}}}})
		require.NoError(t, err)
		require.Len(t, out.Subnets, 1)
		return aws.ToString(out.Subnets[0].SubnetId)
	}
	const a, b = `"ptr://aws:EC2.Subnet/a/id"`, `"ptr://aws:EC2.Subnet/b/id"`

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(tgwAttachmentConfig, endpoint, a, `applianceModeSupport = true`))
	mustRun(t, dir, "apply", "--auto-approve")
	t.Cleanup(func() { _, _ = run(t, dir, "destroy", "--auto-approve") })
	att := attachment()
	id := aws.ToString(att.TransitGatewayAttachmentId)
	assert.Equal(t, ec2types.ApplianceModeSupportValueEnable, att.Options.ApplianceModeSupport)
	out := mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	assert.NotContains(t, out, "ERROR")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// Another subnet and new options update the attachment in place.
	writeConfig(t, dir, fmt.Sprintf(tgwAttachmentConfig, endpoint, a+"; "+b, `applianceModeSupport = false
      dnsSupport = false`))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "aws:EC2.TransitGatewayAttachment.main will be updated in-place")
	assert.NotContains(t, out, "will be replaced")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	att = attachment()
	assert.Equal(t, id, aws.ToString(att.TransitGatewayAttachmentId), "same attachment")
	assert.ElementsMatch(t, []string{subnet("10.0.1.0/24"), subnet("10.0.2.0/24")}, att.SubnetIds)
	assert.Equal(t, ec2types.ApplianceModeSupportValueDisable, att.Options.ApplianceModeSupport)
	assert.Equal(t, ec2types.DnsSupportValueDisable, att.Options.DnsSupport)
	out = mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// Removing a subnet or changing an option outside Picklr is drift, and
	// apply restores both, even though the subnets are references.
	_, err = client.ModifyTransitGatewayVpcAttachment(ctx, &ec2.ModifyTransitGatewayVpcAttachmentInput{TransitGatewayAttachmentId: aws.String(id),
		RemoveSubnetIds: []string{subnet("10.0.2.0/24")},
		Options:         &ec2types.ModifyTransitGatewayVpcAttachmentRequestOptions{DnsSupport: ec2types.DnsSupportValueEnable}})
	require.NoError(t, err)
	out = mustRun(t, dir, "refresh")
	assert.Contains(t, out, "aws:EC2.TransitGatewayAttachment.main: DRIFTED")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	att = attachment()
	assert.Len(t, att.SubnetIds, 2)
	assert.Equal(t, ec2types.DnsSupportValueDisable, att.Options.DnsSupport)
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")
}
