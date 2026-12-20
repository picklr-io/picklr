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
	"github.com/aws/aws-sdk-go-v2/service/rds"
	rdstypes "github.com/aws/aws-sdk-go-v2/service/rds/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// rdsGroupsConfig is a DB parameter group and a DB subnet group in a VPC
// with three subnets: %[1]s is the emulator endpoint, %[2]s the parameter
// value, %[3]s the subnet group's description and %[4]s its second subnet.
const rdsGroupsConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/EC2.pkl"
import "picklr:/aws/RDS.pkl"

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
    new EC2.Subnet { name = "c"; vpcId = "ptr://aws:EC2.Vpc/main/id"; cidrBlock = "10.0.3.0/24"; availabilityZone = "us-east-1c" }
  }
  dbParameterGroups {
    new RDS.DBParameterGroup {
      name = "app"
      family = "mysql8.0"
      parameters = new Listing {
        new RDS.Parameter { name = "max_connections"; value = "%[2]s" }
        new RDS.Parameter { name = "slow_query_log"; value = "1" }
      }
    }
  }
  dbSubnetGroups {
    new RDS.DBSubnetGroup {
      name = "app"
      description = "%[3]s"
      subnetIds { "ptr://aws:EC2.Subnet/a/id"; "ptr://aws:EC2.Subnet/%[4]s/id" }
    }
  }
}
`

// TestRDSGroups_AWS changes a parameter group's parameters and a subnet
// group's description and subnets in place, and checks changes made outside
// Picklr are drift that apply undoes.
func TestRDSGroups_AWS(t *testing.T) {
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
	client := rds.NewFromConfig(cfg)
	ec2Client := ec2.NewFromConfig(cfg)
	params := func() map[string]string {
		out, err := client.DescribeDBParameters(ctx, &rds.DescribeDBParametersInput{
			DBParameterGroupName: aws.String("app"), Source: aws.String("user")})
		require.NoError(t, err)
		m := map[string]string{}
		for _, p := range out.Parameters {
			m[aws.ToString(p.ParameterName)] = aws.ToString(p.ParameterValue)
		}
		return m
	}
	subnetGroup := func() (string, []string) {
		out, err := client.DescribeDBSubnetGroups(ctx, &rds.DescribeDBSubnetGroupsInput{DBSubnetGroupName: aws.String("app")})
		require.NoError(t, err)
		require.Len(t, out.DBSubnetGroups, 1)
		g := out.DBSubnetGroups[0]
		var cidrs []string
		for _, s := range g.Subnets {
			sn, err := ec2Client.DescribeSubnets(ctx, &ec2.DescribeSubnetsInput{SubnetIds: []string{aws.ToString(s.SubnetIdentifier)}})
			require.NoError(t, err)
			cidrs = append(cidrs, aws.ToString(sn.Subnets[0].CidrBlock))
		}
		sort.Strings(cidrs)
		return aws.ToString(g.DBSubnetGroupDescription), cidrs
	}

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(rdsGroupsConfig, endpoint, "100", "App databases", "b"))
	mustRun(t, dir, "apply", "--auto-approve")
	t.Cleanup(func() { _, _ = run(t, dir, "destroy", "--auto-approve") })
	out := mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	assert.NotContains(t, out, "ERROR")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// A new parameter value, description and subnet change both groups in
	// place.
	writeConfig(t, dir, fmt.Sprintf(rdsGroupsConfig, endpoint, "200", "Primary databases", "c"))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "aws:RDS.DBParameterGroup.app will be updated in-place")
	assert.Contains(t, out, "aws:RDS.DBSubnetGroup.app will be updated in-place")
	assert.NotContains(t, out, "will be replaced")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 2 changed, 0 destroyed")
	assert.Equal(t, map[string]string{"max_connections": "200", "slow_query_log": "1"}, params())
	desc, cidrs := subnetGroup()
	assert.Equal(t, "Primary databases", desc)
	assert.Equal(t, []string{"10.0.1.0/24", "10.0.3.0/24"}, cidrs)
	out = mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// Changes made outside Picklr are drift, and apply restores them.
	_, err = client.ModifyDBParameterGroup(ctx, &rds.ModifyDBParameterGroupInput{
		DBParameterGroupName: aws.String("app"),
		Parameters: []rdstypes.Parameter{{ParameterName: aws.String("max_connections"),
			ParameterValue: aws.String("5"), ApplyMethod: rdstypes.ApplyMethodImmediate}},
	})
	require.NoError(t, err)
	g, err := client.DescribeDBSubnetGroups(ctx, &rds.DescribeDBSubnetGroupsInput{DBSubnetGroupName: aws.String("app")})
	require.NoError(t, err)
	var ids []string
	for _, s := range g.DBSubnetGroups[0].Subnets {
		ids = append(ids, aws.ToString(s.SubnetIdentifier))
	}
	_, err = client.ModifyDBSubnetGroup(ctx, &rds.ModifyDBSubnetGroupInput{
		DBSubnetGroupName: aws.String("app"), DBSubnetGroupDescription: aws.String("changed"), SubnetIds: ids})
	require.NoError(t, err)
	out = mustRun(t, dir, "refresh")
	assert.Contains(t, out, "aws:RDS.DBParameterGroup.app: DRIFTED")
	assert.Contains(t, out, "aws:RDS.DBSubnetGroup.app: DRIFTED")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 2 changed, 0 destroyed")
	assert.Equal(t, "200", params()["max_connections"])
	desc, _ = subnetGroup()
	assert.Equal(t, "Primary databases", desc)
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")
}
