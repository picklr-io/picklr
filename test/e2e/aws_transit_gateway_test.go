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

// transitGatewayConfig is a transit gateway: %[1]s is the emulator endpoint
// and %[2]s its settings.
const transitGatewayConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/EC2.pkl"

aws {
  region = "us-east-1"
  endpoint = "%[1]s"
  accessKey = "test"
  secretKey = "test"

  transitGateways {
    new EC2.TransitGateway {
      name = "hub"
      %[2]s
    }
  }
}
`

// TestTransitGateway_AWS changes a transit gateway's description and options
// in place, and checks a change made outside Picklr is drift that apply
// undoes.
func TestTransitGateway_AWS(t *testing.T) {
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
	gateway := func() ec2types.TransitGateway {
		out, err := client.DescribeTransitGateways(ctx, &ec2.DescribeTransitGatewaysInput{Filters: []ec2types.Filter{
			{Name: aws.String("state"), Values: []string{"available", "pending"}}}})
		require.NoError(t, err)
		require.Len(t, out.TransitGateways, 1)
		return out.TransitGateways[0]
	}

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(transitGatewayConfig, endpoint, `description = "Shared hub"
      autoAcceptSharedAttachments = true`))
	mustRun(t, dir, "apply", "--auto-approve")
	t.Cleanup(func() { _, _ = run(t, dir, "destroy", "--auto-approve") })
	tg := gateway()
	id := aws.ToString(tg.TransitGatewayId)
	assert.Equal(t, ec2types.AutoAcceptSharedAttachmentsValueEnable, tg.Options.AutoAcceptSharedAttachments)
	out := mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	assert.NotContains(t, out, "ERROR")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// A new description, DNS support off and auto-accept removed (back to
	// AWS's default) change the transit gateway in place.
	writeConfig(t, dir, fmt.Sprintf(transitGatewayConfig, endpoint, `description = "Regional hub"
      dnsSupport = false`))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "aws:EC2.TransitGateway.hub will be updated in-place")
	assert.NotContains(t, out, "will be replaced")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	tg = gateway()
	assert.Equal(t, id, aws.ToString(tg.TransitGatewayId), "same transit gateway")
	assert.Equal(t, "Regional hub", aws.ToString(tg.Description))
	assert.Equal(t, ec2types.DnsSupportValueDisable, tg.Options.DnsSupport)
	assert.Equal(t, ec2types.AutoAcceptSharedAttachmentsValueDisable, tg.Options.AutoAcceptSharedAttachments)
	out = mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// A change made outside Picklr is drift, and apply restores it.
	_, err = client.ModifyTransitGateway(ctx, &ec2.ModifyTransitGatewayInput{TransitGatewayId: &id,
		Description: aws.String("changed"),
		Options:     &ec2types.ModifyTransitGatewayOptions{DnsSupport: ec2types.DnsSupportValueEnable}})
	require.NoError(t, err)
	out = mustRun(t, dir, "refresh")
	assert.Contains(t, out, "aws:EC2.TransitGateway.hub: DRIFTED")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	tg = gateway()
	assert.Equal(t, "Regional hub", aws.ToString(tg.Description))
	assert.Equal(t, ec2types.DnsSupportValueDisable, tg.Options.DnsSupport)
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")
}
