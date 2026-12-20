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

// vpcAclConfig is a VPC with a network ACL: %[1]s is the emulator endpoint,
// %[2]s the VPC's DNS settings and %[3]s the ACL's ingress entries.
const vpcAclConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/EC2.pkl"

aws {
  region = "us-east-1"
  endpoint = "%[1]s"
  accessKey = "test"
  secretKey = "test"

  vpcs {
    new EC2.Vpc {
      name = "main"
      cidrBlock = "10.0.0.0/16"
      %[2]s
    }
  }
  networkAcls {
    new EC2.NetworkAcl {
      name = "web"
      vpcId = "ptr://aws:EC2.Vpc/main/id"
      ingress = new Listing {
        %[3]s
      }
      egress = new Listing {
        new EC2.NetworkAclEntry { ruleNumber = 100; protocol = "-1"; ruleAction = "allow"; cidrBlock = "0.0.0.0/0" }
      }
    }
  }
}
`

const (
	httpEntry  = `new EC2.NetworkAclEntry { ruleNumber = 100; protocol = "6"; ruleAction = "allow"; cidrBlock = "0.0.0.0/0"; fromPort = 80; toPort = 80 }`
	httpsEntry = `new EC2.NetworkAclEntry { ruleNumber = 110; protocol = "6"; ruleAction = "allow"; cidrBlock = "0.0.0.0/0"; fromPort = 443; toPort = 443 }`
	denyEntry  = `new EC2.NetworkAclEntry { ruleNumber = 110; protocol = "6"; ruleAction = "deny"; cidrBlock = "0.0.0.0/0"; fromPort = 443; toPort = 443 }`
	dnsEntry   = `new EC2.NetworkAclEntry { ruleNumber = 120; protocol = "17"; ruleAction = "allow"; cidrBlock = "10.0.0.0/8"; fromPort = 53; toPort = 53 }`
)

// TestVpcNetworkAcl_AWS changes a VPC's DNS settings and a network ACL's
// entries in place, and checks changes made outside Picklr are drift that
// apply undoes.
func TestVpcNetworkAcl_AWS(t *testing.T) {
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
	vpcID := func() string {
		out, err := client.DescribeVpcs(ctx, &ec2.DescribeVpcsInput{Filters: []ec2types.Filter{
			{Name: aws.String("cidr-block"), Values: []string{"10.0.0.0/16"}}}})
		require.NoError(t, err)
		for _, v := range out.Vpcs {
			if !aws.ToBool(v.IsDefault) {
				return aws.ToString(v.VpcId)
			}
		}
		t.Fatal("VPC not found")
		return ""
	}
	hostnames := func(id string) bool {
		out, err := client.DescribeVpcAttribute(ctx, &ec2.DescribeVpcAttributeInput{
			VpcId: &id, Attribute: ec2types.VpcAttributeNameEnableDnsHostnames})
		require.NoError(t, err)
		return aws.ToBool(out.EnableDnsHostnames.Value)
	}
	// ingress returns the ACL's ingress entries as rule number to action.
	ingress := func(vpc string) (string, map[int32]string) {
		out, err := client.DescribeNetworkAcls(ctx, &ec2.DescribeNetworkAclsInput{Filters: []ec2types.Filter{
			{Name: aws.String("vpc-id"), Values: []string{vpc}}, {Name: aws.String("default"), Values: []string{"false"}}}})
		require.NoError(t, err)
		require.Len(t, out.NetworkAcls, 1)
		m := map[int32]string{}
		for _, e := range out.NetworkAcls[0].Entries {
			if !aws.ToBool(e.Egress) && aws.ToInt32(e.RuleNumber) != 32767 {
				m[aws.ToInt32(e.RuleNumber)] = string(e.RuleAction)
			}
		}
		return aws.ToString(out.NetworkAcls[0].NetworkAclId), m
	}

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(vpcAclConfig, endpoint, "enableDnsHostnames = true", httpEntry+"\n        "+httpsEntry))
	mustRun(t, dir, "apply", "--auto-approve")
	t.Cleanup(func() { _, _ = run(t, dir, "destroy", "--auto-approve") })
	vpc := vpcID()
	assert.True(t, hostnames(vpc))
	aclID, entries := ingress(vpc)
	assert.Equal(t, map[int32]string{100: "allow", 110: "allow"}, entries)
	out := mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	assert.NotContains(t, out, "ERROR")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// Turning DNS hostnames off and changing, removing and adding entries
	// update the VPC and ACL in place.
	writeConfig(t, dir, fmt.Sprintf(vpcAclConfig, endpoint, "enableDnsHostnames = false", denyEntry+"\n        "+dnsEntry))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "aws:EC2.Vpc.main will be updated in-place")
	assert.Contains(t, out, "aws:EC2.NetworkAcl.web will be updated in-place")
	assert.NotContains(t, out, "will be replaced")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 2 changed, 0 destroyed")
	assert.Equal(t, vpc, vpcID(), "same VPC")
	assert.False(t, hostnames(vpc))
	id, entries := ingress(vpc)
	assert.Equal(t, aclID, id, "same ACL")
	assert.Equal(t, map[int32]string{110: "deny", 120: "allow"}, entries)
	out = mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// Changes made outside Picklr are drift, and apply restores them.
	_, err = client.ModifyVpcAttribute(ctx, &ec2.ModifyVpcAttributeInput{VpcId: &vpc,
		EnableDnsHostnames: &ec2types.AttributeBooleanValue{Value: aws.Bool(true)}})
	require.NoError(t, err)
	_, err = client.ReplaceNetworkAclEntry(ctx, &ec2.ReplaceNetworkAclEntryInput{NetworkAclId: &aclID,
		RuleNumber: aws.Int32(110), Protocol: aws.String("6"), RuleAction: ec2types.RuleActionAllow, Egress: aws.Bool(false),
		CidrBlock: aws.String("0.0.0.0/0"), PortRange: &ec2types.PortRange{From: aws.Int32(443), To: aws.Int32(443)}})
	require.NoError(t, err)
	_, err = client.CreateNetworkAclEntry(ctx, &ec2.CreateNetworkAclEntryInput{NetworkAclId: &aclID,
		RuleNumber: aws.Int32(200), Protocol: aws.String("-1"), RuleAction: ec2types.RuleActionAllow, Egress: aws.Bool(false),
		CidrBlock: aws.String("0.0.0.0/0")})
	require.NoError(t, err)
	out = mustRun(t, dir, "refresh")
	assert.Contains(t, out, "aws:EC2.Vpc.main: DRIFTED")
	assert.Contains(t, out, "aws:EC2.NetworkAcl.web: DRIFTED")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 2 changed, 0 destroyed")
	assert.False(t, hostnames(vpc))
	_, entries = ingress(vpc)
	assert.Equal(t, map[int32]string{110: "deny", 120: "allow"}, entries)
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")
}
