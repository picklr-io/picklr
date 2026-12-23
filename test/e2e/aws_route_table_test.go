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

// routeTableConfig is a VPC with an internet gateway, a NAT gateway and a
// route table: %[1]s is the emulator endpoint and %[2]s the table's routes.
const routeTableConfig = `amends "picklr:/Config.pkl"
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
    new EC2.Subnet { name = "public"; vpcId = "ptr://aws:EC2.Vpc/main/id"; cidrBlock = "10.0.1.0/24" }
  }
  internetGateways {
    new EC2.InternetGateway { name = "igw"; vpcId = "ptr://aws:EC2.Vpc/main/id" }
  }
  elasticIPs {
    new EC2.ElasticIP { name = "nat" }
  }
  natGateways {
    new EC2.NatGateway {
      name = "nat"
      subnetId = "ptr://aws:EC2.Subnet/public/id"
      allocationId = "ptr://aws:EC2.ElasticIP/nat/allocationId"
    }
  }
  routeTables {
    new EC2.RouteTable {
      name = "main"
      vpcId = "ptr://aws:EC2.Vpc/main/id"
      routes = new Listing {
        %[2]s
      }
    }
  }
}
`

const (
	defaultViaIGW   = `new EC2.Route { destinationCidrBlock = "0.0.0.0/0"; gatewayId = "ptr://aws:EC2.InternetGateway/igw/id" }`
	defaultViaNAT   = `new EC2.Route { destinationCidrBlock = "0.0.0.0/0"; natGatewayId = "ptr://aws:EC2.NatGateway/nat/id" }`
	peerViaIGW      = `new EC2.Route { destinationCidrBlock = "192.168.0.0/16"; gatewayId = "ptr://aws:EC2.InternetGateway/igw/id" }`
	partnerViaIGW   = `new EC2.Route { destinationCidrBlock = "172.16.0.0/12"; gatewayId = "ptr://aws:EC2.InternetGateway/igw/id" }`
	routesSeparator = "\n        "
)

// TestRouteTable_AWS adds, replaces and removes routes in place, and checks a
// route changed outside Picklr is drift that apply undoes, although the
// configured gateways are references.
func TestRouteTable_AWS(t *testing.T) {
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
	// routes returns the table's ID and its routes as destination to target.
	routes := func() (string, map[string]string) {
		out, err := client.DescribeRouteTables(ctx, &ec2.DescribeRouteTablesInput{Filters: []ec2types.Filter{
			{Name: aws.String("association.main"), Values: []string{"false"}}}})
		require.NoError(t, err)
		var table *ec2types.RouteTable
		for i, rt := range out.RouteTables {
			if len(rt.Associations) == 0 {
				table = &out.RouteTables[i]
			}
		}
		require.NotNil(t, table)
		m := map[string]string{}
		for _, r := range table.Routes {
			if aws.ToString(r.GatewayId) == "local" {
				continue
			}
			target := aws.ToString(r.GatewayId)
			if r.NatGatewayId != nil {
				target = aws.ToString(r.NatGatewayId)
			}
			m[aws.ToString(r.DestinationCidrBlock)] = target[:3]
		}
		return aws.ToString(table.RouteTableId), m
	}

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(routeTableConfig, endpoint, defaultViaIGW+routesSeparator+peerViaIGW))
	mustRun(t, dir, "apply", "--auto-approve")
	t.Cleanup(func() { _, _ = run(t, dir, "destroy", "--auto-approve") })
	id, got := routes()
	assert.Equal(t, map[string]string{"0.0.0.0/0": "igw", "192.168.0.0/16": "igw"}, got)
	out := mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	assert.NotContains(t, out, "ERROR")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// Sending the default route through the NAT gateway, dropping one route
	// and adding another update the table in place.
	writeConfig(t, dir, fmt.Sprintf(routeTableConfig, endpoint, defaultViaNAT+routesSeparator+partnerViaIGW))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "aws:EC2.RouteTable.main will be updated in-place")
	assert.NotContains(t, out, "will be replaced")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	newID, got := routes()
	assert.Equal(t, id, newID, "same route table")
	assert.Equal(t, map[string]string{"0.0.0.0/0": "nat", "172.16.0.0/12": "igw"}, got)
	out = mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// A route deleted outside Picklr is drift, and apply restores it.
	_, err = client.DeleteRoute(ctx, &ec2.DeleteRouteInput{RouteTableId: &id, DestinationCidrBlock: aws.String("172.16.0.0/12")})
	require.NoError(t, err)
	out = mustRun(t, dir, "refresh")
	assert.Contains(t, out, "aws:EC2.RouteTable.main: DRIFTED")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	_, got = routes()
	assert.Equal(t, map[string]string{"0.0.0.0/0": "nat", "172.16.0.0/12": "igw"}, got)
	out = mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")
}
