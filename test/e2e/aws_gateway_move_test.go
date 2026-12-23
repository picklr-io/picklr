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

// internetGatewayMoveConfig is an internet gateway attached to one of two
// VPCs: %[1]s is the emulator endpoint and %[2]s the VPC.
const internetGatewayMoveConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/EC2.pkl"

aws {
  region = "us-east-1"
  endpoint = "%[1]s"
  accessKey = "test"
  secretKey = "test"

  vpcs {
    new EC2.Vpc { name = "blue"; cidrBlock = "10.0.0.0/16" }
    new EC2.Vpc { name = "green"; cidrBlock = "10.1.0.0/16" }
  }
  internetGateways {
    new EC2.InternetGateway { name = "edge"; vpcId = "ptr://aws:EC2.Vpc/%[2]s/id" }
  }
}
`

// ec2Setup returns an EC2 client for the emulator and a function that
// finds a VPC's ID by CIDR block.
func ec2Setup(t *testing.T, endpoint string) (context.Context, *ec2.Client, func(cidr string) string) {
	ctx := context.Background()
	cfg, err := config.LoadDefaultConfig(ctx, config.WithRegion("us-east-1"), config.WithBaseEndpoint(endpoint),
		config.WithCredentialsProvider(credentials.NewStaticCredentialsProvider("test", "test", "")))
	require.NoError(t, err)
	client := ec2.NewFromConfig(cfg)
	vpc := func(cidr string) string {
		out, err := client.DescribeVpcs(ctx, &ec2.DescribeVpcsInput{Filters: []ec2types.Filter{{Name: aws.String("cidr"), Values: []string{cidr}}}})
		require.NoError(t, err)
		require.Len(t, out.Vpcs, 1)
		return aws.ToString(out.Vpcs[0].VpcId)
	}
	return ctx, client, vpc
}

// TestInternetGatewayMove_AWS moves an internet gateway to another VPC in
// place, and checks a gateway moved outside Picklr is drift that apply
// undoes, though the VPC is a reference.
func TestInternetGatewayMove_AWS(t *testing.T) {
	endpoint := os.Getenv(awsEndpointEnv)
	if endpoint == "" {
		t.Skipf("set %s to an AWS emulator endpoint to run", awsEndpointEnv)
	}
	t.Setenv("PICKLR_STRICT_DECODE", "1")
	resetEmulator(t, endpoint)
	ctx, client, vpc := ec2Setup(t, endpoint)
	gateway := func() (string, []string) {
		out, err := client.DescribeInternetGateways(ctx, &ec2.DescribeInternetGatewaysInput{})
		require.NoError(t, err)
		require.Len(t, out.InternetGateways, 1)
		var vpcs []string
		for _, a := range out.InternetGateways[0].Attachments {
			vpcs = append(vpcs, aws.ToString(a.VpcId))
		}
		return aws.ToString(out.InternetGateways[0].InternetGatewayId), vpcs
	}

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(internetGatewayMoveConfig, endpoint, "blue"))
	mustRun(t, dir, "apply", "--auto-approve")
	t.Cleanup(func() { _, _ = run(t, dir, "destroy", "--auto-approve") })
	id, vpcs := gateway()
	assert.Equal(t, []string{vpc("10.0.0.0/16")}, vpcs)
	out := mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	assert.NotContains(t, out, "ERROR")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// A new VPC moves the gateway in place.
	writeConfig(t, dir, fmt.Sprintf(internetGatewayMoveConfig, endpoint, "green"))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "aws:EC2.InternetGateway.edge will be updated in-place")
	assert.NotContains(t, out, "will be replaced")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	gotID, vpcs := gateway()
	assert.Equal(t, id, gotID, "same gateway")
	assert.Equal(t, []string{vpc("10.1.0.0/16")}, vpcs)
	out = mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// A gateway detached outside Picklr is drift, and apply re-attaches it.
	_, err := client.DetachInternetGateway(ctx, &ec2.DetachInternetGatewayInput{InternetGatewayId: aws.String(id), VpcId: aws.String(vpc("10.1.0.0/16"))})
	require.NoError(t, err)
	out = mustRun(t, dir, "refresh")
	assert.Contains(t, out, "aws:EC2.InternetGateway.edge: DRIFTED")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	_, vpcs = gateway()
	assert.Equal(t, []string{vpc("10.1.0.0/16")}, vpcs)
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")
}

// vpnGatewayMoveConfig is a VPN gateway attached to one of two VPCs: %[1]s
// is the emulator endpoint and %[2]s the VPC.
const vpnGatewayMoveConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/EC2.pkl"
import "picklr:/aws/VPN.pkl"

aws {
  region = "us-east-1"
  endpoint = "%[1]s"
  accessKey = "test"
  secretKey = "test"

  vpcs {
    new EC2.Vpc { name = "blue"; cidrBlock = "10.0.0.0/16" }
    new EC2.Vpc { name = "green"; cidrBlock = "10.1.0.0/16" }
  }
  vpnGateways {
    new VPN.VpnGateway { name = "office"; vpcId = "ptr://aws:EC2.Vpc/%[2]s/id" }
  }
}
`

// TestVpnGatewayMove_AWS moves a VPN gateway to another VPC in place, and
// checks a gateway detached outside Picklr is drift that apply undoes.
func TestVpnGatewayMove_AWS(t *testing.T) {
	endpoint := os.Getenv(awsEndpointEnv)
	if endpoint == "" {
		t.Skipf("set %s to an AWS emulator endpoint to run", awsEndpointEnv)
	}
	t.Setenv("PICKLR_STRICT_DECODE", "1")
	resetEmulator(t, endpoint)
	ctx, client, vpc := ec2Setup(t, endpoint)
	gateway := func() (string, []string) {
		out, err := client.DescribeVpnGateways(ctx, &ec2.DescribeVpnGatewaysInput{})
		require.NoError(t, err)
		var live []ec2types.VpnGateway
		for _, g := range out.VpnGateways {
			if g.State != ec2types.VpnStateDeleted {
				live = append(live, g)
			}
		}
		require.Len(t, live, 1)
		var vpcs []string
		for _, a := range live[0].VpcAttachments {
			if a.State == ec2types.AttachmentStatusAttached {
				vpcs = append(vpcs, aws.ToString(a.VpcId))
			}
		}
		return aws.ToString(live[0].VpnGatewayId), vpcs
	}

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(vpnGatewayMoveConfig, endpoint, "blue"))
	mustRun(t, dir, "apply", "--auto-approve")
	t.Cleanup(func() { _, _ = run(t, dir, "destroy", "--auto-approve") })
	id, vpcs := gateway()
	assert.Equal(t, []string{vpc("10.0.0.0/16")}, vpcs)
	out := mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	assert.NotContains(t, out, "ERROR")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// A new VPC moves the gateway in place.
	writeConfig(t, dir, fmt.Sprintf(vpnGatewayMoveConfig, endpoint, "green"))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "aws:VPN.VpnGateway.office will be updated in-place")
	assert.NotContains(t, out, "will be replaced")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	gotID, vpcs := gateway()
	assert.Equal(t, id, gotID, "same gateway")
	assert.Equal(t, []string{vpc("10.1.0.0/16")}, vpcs)
	out = mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// A gateway detached outside Picklr is drift, and apply re-attaches it.
	_, err := client.DetachVpnGateway(ctx, &ec2.DetachVpnGatewayInput{VpnGatewayId: aws.String(id), VpcId: aws.String(vpc("10.1.0.0/16"))})
	require.NoError(t, err)
	out = mustRun(t, dir, "refresh")
	assert.Contains(t, out, "aws:VPN.VpnGateway.office: DRIFTED")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	_, vpcs = gateway()
	assert.Equal(t, []string{vpc("10.1.0.0/16")}, vpcs)
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// Destroy detaches the gateway before deleting it.
	mustRun(t, dir, "destroy", "--auto-approve")
}
