package e2e

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// replaceDependentsConfig is a VPC with a subnet and a security group in
// it: %[1]s is the emulator endpoint and %[2]s the VPC's second octet.
const replaceDependentsConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/EC2.pkl"

aws {
  region = "us-east-1"
  endpoint = "%[1]s"
  accessKey = "test"
  secretKey = "test"

  vpcs {
    new EC2.Vpc { name = "main"; cidrBlock = "10.%[2]s.0.0/16" }
  }
  subnets {
    new EC2.Subnet { name = "a"; vpcId = "ptr://aws:EC2.Vpc/main/id"; cidrBlock = "10.%[2]s.1.0/24" }
  }
  securityGroups {
    new EC2.SecurityGroup { name = "web"; vpcId = "ptr://aws:EC2.Vpc/main/id" }
  }
}
`

// TestReplaceDependents_AWS replaces a VPC: the security group in it,
// whose configuration doesn't change, is replaced too because its VPC is
// known only after apply, and the subnet and group are destroyed before
// the VPC, which AWS refuses to delete while they exist.
func TestReplaceDependents_AWS(t *testing.T) {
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
	vpcOf := func(cidr string) string {
		out, err := client.DescribeVpcs(ctx, &ec2.DescribeVpcsInput{})
		require.NoError(t, err)
		for _, v := range out.Vpcs {
			if aws.ToString(v.CidrBlock) == cidr {
				return aws.ToString(v.VpcId)
			}
		}
		return ""
	}
	groupVpc := func() string {
		out, err := client.DescribeSecurityGroups(ctx, &ec2.DescribeSecurityGroupsInput{GroupNames: nil})
		require.NoError(t, err)
		for _, g := range out.SecurityGroups {
			if aws.ToString(g.GroupName) == "web" {
				return aws.ToString(g.VpcId)
			}
		}
		return ""
	}

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(replaceDependentsConfig, endpoint, "0"))
	mustRun(t, dir, "apply", "--auto-approve")
	t.Cleanup(func() { _, _ = run(t, dir, "destroy", "--auto-approve") })
	old := vpcOf("10.0.0.0/16")
	require.NotEmpty(t, old)
	assert.Equal(t, old, groupVpc())

	writeConfig(t, dir, fmt.Sprintf(replaceDependentsConfig, endpoint, "1"))
	out := mustRun(t, dir, "plan")
	assert.Contains(t, out, "aws:EC2.Vpc.main will be replaced")
	assert.Contains(t, out, "aws:EC2.Subnet.a will be replaced")
	assert.Contains(t, out, "aws:EC2.SecurityGroup.web will be replaced")
	assert.Contains(t, out, `vpc_id = "ptr://aws:EC2.Vpc/main/id" -> "(known after apply)"`)
	assert.Contains(t, out, "Replace: 3")

	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "3 added, 0 changed, 3 destroyed")
	assert.Less(t, strings.Index(out, "aws:EC2.SecurityGroup.web: Destroying"), strings.Index(out, "aws:EC2.Vpc.main: Destroying"))
	assert.Less(t, strings.Index(out, "aws:EC2.Subnet.a: Destroying"), strings.Index(out, "aws:EC2.Vpc.main: Destroying"))
	assert.Empty(t, vpcOf("10.0.0.0/16"), "the old VPC is gone")
	newVpc := vpcOf("10.1.0.0/16")
	require.NotEmpty(t, newVpc)
	assert.Equal(t, newVpc, groupVpc(), "the group moved to the new VPC")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")
}
