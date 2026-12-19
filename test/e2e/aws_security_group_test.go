package e2e

import (
	"context"
	"fmt"
	"os"
	"sort"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// sgConfig is a VPC and a security group: %[1]s is the emulator endpoint and
// %[2]s the group's rules.
const sgConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/EC2.pkl"

aws {
  region = "us-east-1"
  endpoint = "%[1]s"
  accessKey = "test"
  secretKey = "test"

  vpcs {
    new EC2.Vpc { name = "net"; cidrBlock = "10.0.0.0/16" }
  }
  securityGroups {
    new EC2.SecurityGroup {
      name = "web"
      vpcId = "ptr://aws:EC2.Vpc/net/id"
      %[2]s
    }
  }
}
`

func sgRule(port int, cidrs ...string) string {
	list := ""
	for _, c := range cidrs {
		list += fmt.Sprintf("%q; ", c)
	}
	return fmt.Sprintf(`new EC2.SecurityGroupRule { fromPort = %d; toPort = %d; protocol = "tcp"; cidrBlocks { %s} }`, port, port, list)
}

// TestSecurityGroupRules_AWS adds and removes security group rules in place,
// keeping the group, and checks a rule added outside Picklr is drift that
// apply removes.
func TestSecurityGroupRules_AWS(t *testing.T) {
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
	ec2c := ec2.NewFromConfig(cfg)
	group := func() types.SecurityGroup {
		out, err := ec2c.DescribeSecurityGroups(ctx, &ec2.DescribeSecurityGroupsInput{
			Filters: []types.Filter{{Name: aws.String("group-name"), Values: []string{"web"}}}})
		require.NoError(t, err)
		require.Len(t, out.SecurityGroups, 1)
		return out.SecurityGroups[0]
	}
	rules := func(perms []types.IpPermission) []string {
		var out []string
		for _, p := range perms {
			for _, r := range p.IpRanges {
				out = append(out, fmt.Sprintf("%s:%d %s", aws.ToString(p.IpProtocol), aws.ToInt32(p.FromPort), aws.ToString(r.CidrIp)))
			}
		}
		sort.Strings(out)
		return out
	}

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(sgConfig, endpoint, `ingress { `+sgRule(22, "10.0.0.0/8", "192.168.0.0/16")+` }
      egress { `+sgRule(443, "0.0.0.0/0")+` }`))
	mustRun(t, dir, "apply", "--auto-approve")
	t.Cleanup(func() { _, _ = run(t, dir, "destroy", "--auto-approve") })
	sg := group()
	id := aws.ToString(sg.GroupId)
	assert.Equal(t, []string{"tcp:22 10.0.0.0/8", "tcp:22 192.168.0.0/16"}, rules(sg.IpPermissions))
	assert.Equal(t, []string{"tcp:443 0.0.0.0/0"}, rules(sg.IpPermissionsEgress), "configured egress replaces the default")
	out := mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	assert.NotContains(t, out, "ERROR")

	// Rules change in place; unset egress restores the AWS default.
	writeConfig(t, dir, fmt.Sprintf(sgConfig, endpoint, `ingress { `+sgRule(22, "10.0.0.0/8")+`; `+sgRule(80, "0.0.0.0/0")+` }`))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "aws:EC2.SecurityGroup.web will be updated in-place")
	assert.NotContains(t, out, "will be replaced")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	sg = group()
	assert.Equal(t, id, aws.ToString(sg.GroupId))
	assert.Equal(t, []string{"tcp:22 10.0.0.0/8", "tcp:80 0.0.0.0/0"}, rules(sg.IpPermissions))
	assert.Equal(t, []string{"-1:0 0.0.0.0/0"}, rules(sg.IpPermissionsEgress))
	out = mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// A rule opened outside Picklr is drift, and apply closes it.
	_, err = ec2c.AuthorizeSecurityGroupIngress(ctx, &ec2.AuthorizeSecurityGroupIngressInput{GroupId: &id,
		IpPermissions: []types.IpPermission{{IpProtocol: aws.String("tcp"), FromPort: aws.Int32(3306), ToPort: aws.Int32(3306),
			IpRanges: []types.IpRange{{CidrIp: aws.String("0.0.0.0/0")}}}}})
	require.NoError(t, err)
	out = mustRun(t, dir, "refresh")
	assert.Contains(t, out, "aws:EC2.SecurityGroup.web: DRIFTED")
	assert.Contains(t, out, "ingress")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	assert.Equal(t, []string{"tcp:22 10.0.0.0/8", "tcp:80 0.0.0.0/0"}, rules(group().IpPermissions))

	// The description can't change in place.
	writeConfig(t, dir, fmt.Sprintf(sgConfig, endpoint, `description = "web tier"`))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "will be replaced")
}
