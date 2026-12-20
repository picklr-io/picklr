package e2e

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	elb "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2"
	"github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// loadBalancerConfig is a load balancer in a VPC with three subnets and two
// security groups: %[1]s is the emulator endpoint and %[2]s its settings.
const loadBalancerConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/EC2.pkl"
import "picklr:/aws/ELBv2.pkl"

aws {
  region = "us-east-1"
  endpoint = "%[1]s"
  accessKey = "test"
  secretKey = "test"

  vpcs { new EC2.Vpc { name = "net"; cidrBlock = "10.0.0.0/16" } }
  subnets {
    new EC2.Subnet { name = "a"; vpcId = "ptr://aws:EC2.Vpc/net/id"; cidrBlock = "10.0.1.0/24"; availabilityZone = "us-east-1a" }
    new EC2.Subnet { name = "b"; vpcId = "ptr://aws:EC2.Vpc/net/id"; cidrBlock = "10.0.2.0/24"; availabilityZone = "us-east-1b" }
    new EC2.Subnet { name = "c"; vpcId = "ptr://aws:EC2.Vpc/net/id"; cidrBlock = "10.0.3.0/24"; availabilityZone = "us-east-1c" }
  }
  securityGroups {
    new EC2.SecurityGroup { name = "web"; description = "web"; vpcId = "ptr://aws:EC2.Vpc/net/id" }
    new EC2.SecurityGroup { name = "admin"; description = "admin"; vpcId = "ptr://aws:EC2.Vpc/net/id" }
  }
  loadBalancers {
    new ELBv2.LoadBalancer {
      name = "edge"
      %[2]s
    }
  }
}
`

const twoSubnets = `subnets { "ptr://aws:EC2.Subnet/a/id"; "ptr://aws:EC2.Subnet/b/id" }
      securityGroups { "ptr://aws:EC2.SecurityGroup/web/id" }`

const threeSubnets = `subnets { "ptr://aws:EC2.Subnet/a/id"; "ptr://aws:EC2.Subnet/b/id"; "ptr://aws:EC2.Subnet/c/id" }
      securityGroups { "ptr://aws:EC2.SecurityGroup/web/id"; "ptr://aws:EC2.SecurityGroup/admin/id" }
      idleTimeoutSeconds = 120`

// TestLoadBalancer_AWS changes a load balancer's subnets, security groups and
// attributes in place, and checks an idle timeout changed outside Picklr is
// drift that apply undoes.
func TestLoadBalancer_AWS(t *testing.T) {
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
	lbc := elb.NewFromConfig(cfg)
	describe := func() types.LoadBalancer {
		out, err := lbc.DescribeLoadBalancers(ctx, &elb.DescribeLoadBalancersInput{Names: []string{"edge"}})
		require.NoError(t, err)
		require.Len(t, out.LoadBalancers, 1)
		return out.LoadBalancers[0]
	}
	attr := func(key string) string {
		out, err := lbc.DescribeLoadBalancerAttributes(ctx, &elb.DescribeLoadBalancerAttributesInput{LoadBalancerArn: describe().LoadBalancerArn})
		require.NoError(t, err)
		for _, a := range out.Attributes {
			if aws.ToString(a.Key) == key {
				return aws.ToString(a.Value)
			}
		}
		return ""
	}

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(loadBalancerConfig, endpoint, twoSubnets))
	mustRun(t, dir, "apply", "--auto-approve")
	t.Cleanup(func() { _, _ = run(t, dir, "destroy", "--auto-approve") })
	arn := aws.ToString(describe().LoadBalancerArn)
	out := mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	assert.NotContains(t, out, "ERROR")

	// Another subnet, security group and idle timeout change it in place.
	writeConfig(t, dir, fmt.Sprintf(loadBalancerConfig, endpoint, threeSubnets))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "aws:ELBv2.LoadBalancer.edge will be updated in-place")
	assert.NotContains(t, out, "will be replaced")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	lb := describe()
	assert.Equal(t, arn, aws.ToString(lb.LoadBalancerArn), "same load balancer")
	assert.Len(t, lb.AvailabilityZones, 3)
	assert.Len(t, lb.SecurityGroups, 2)
	assert.Equal(t, "120", attr("idle_timeout.timeout_seconds"))
	out = mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// An idle timeout changed outside Picklr is drift, and apply restores it.
	_, err = lbc.ModifyLoadBalancerAttributes(ctx, &elb.ModifyLoadBalancerAttributesInput{LoadBalancerArn: aws.String(arn),
		Attributes: []types.LoadBalancerAttribute{{Key: aws.String("idle_timeout.timeout_seconds"), Value: aws.String("300")}}})
	require.NoError(t, err)
	out = mustRun(t, dir, "refresh")
	assert.Contains(t, out, "aws:ELBv2.LoadBalancer.edge: DRIFTED")
	assert.Contains(t, out, "idle_timeout_seconds")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	assert.Equal(t, "120", attr("idle_timeout.timeout_seconds"))

	// Deletion protection turns on and off in place.
	writeConfig(t, dir, fmt.Sprintf(loadBalancerConfig, endpoint, threeSubnets+"\n      deletionProtection = true"))
	mustRun(t, dir, "apply", "--auto-approve")
	assert.Equal(t, "true", attr("deletion_protection.enabled"))
	writeConfig(t, dir, fmt.Sprintf(loadBalancerConfig, endpoint, threeSubnets))
	mustRun(t, dir, "apply", "--auto-approve")
	assert.Equal(t, "false", attr("deletion_protection.enabled"))
}
