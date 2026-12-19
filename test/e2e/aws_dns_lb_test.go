package e2e

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	elbv2 "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2"
	elbv2types "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2/types"
	"github.com/aws/aws-sdk-go-v2/service/route53"
	r53types "github.com/aws/aws-sdk-go-v2/service/route53/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// dnsLBConfig is a load balancer with two target groups and a listener, and
// a DNS record: %[1]s is the emulator endpoint, %[2]s the health check
// settings of target group "blue", %[3]s the target group the listener
// forwards to, %[4]s the listener port and %[5]s the record settings.
const dnsLBConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/EC2.pkl"
import "picklr:/aws/ELBv2.pkl"
import "picklr:/aws/Route53.pkl"

aws {
  region = "us-east-1"
  endpoint = "%[1]s"
  accessKey = "test"
  secretKey = "test"

  vpcs { new EC2.Vpc { name = "net"; cidrBlock = "10.0.0.0/16" } }
  subnets {
    new EC2.Subnet { name = "a"; vpcId = "ptr://aws:EC2.Vpc/net/id"; cidrBlock = "10.0.1.0/24"; availabilityZone = "us-east-1a" }
    new EC2.Subnet { name = "b"; vpcId = "ptr://aws:EC2.Vpc/net/id"; cidrBlock = "10.0.2.0/24"; availabilityZone = "us-east-1b" }
  }
  loadBalancers {
    new ELBv2.LoadBalancer {
      name = "edge"
      subnets { "ptr://aws:EC2.Subnet/a/id"; "ptr://aws:EC2.Subnet/b/id" }
    }
  }
  targetGroups {
    new ELBv2.TargetGroup { name = "blue"; port = 80; protocol = "HTTP"; vpcId = "ptr://aws:EC2.Vpc/net/id"; %[2]s }
    new ELBv2.TargetGroup { name = "green"; port = 80; protocol = "HTTP"; vpcId = "ptr://aws:EC2.Vpc/net/id" }
  }
  listeners {
    new ELBv2.Listener {
      name = "http"
      loadBalancerArn = "ptr://aws:ELBv2.LoadBalancer/edge/arn"
      port = %[4]s
      protocol = "HTTP"
      defaultActions { new ELBv2.Action { type = "forward"; targetGroupArn = "ptr://aws:ELBv2.TargetGroup/%[3]s/arn" } }
    }
  }
  hostedZones { new Route53.HostedZone { name = "picklr.test." } }
  recordSets {
    new Route53.RecordSet {
      name = "www.picklr.test."
      type = "A"
      zoneId = "ptr://aws:Route53.HostedZone/picklr.test./zone_id"
      %[5]s
    }
  }
}
`

// TestDNSAndLoadBalancer_AWS changes a DNS record, a listener's routing and
// a target group's health check in place, and checks changes made outside
// Picklr are drift that apply undoes.
func TestDNSAndLoadBalancer_AWS(t *testing.T) {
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
	lb, r53 := elbv2.NewFromConfig(cfg), route53.NewFromConfig(cfg)
	targetGroup := func(name string) elbv2types.TargetGroup {
		out, err := lb.DescribeTargetGroups(ctx, &elbv2.DescribeTargetGroupsInput{Names: []string{name}})
		require.NoError(t, err)
		require.Len(t, out.TargetGroups, 1)
		return out.TargetGroups[0]
	}
	listener := func() elbv2types.Listener {
		lbs, err := lb.DescribeLoadBalancers(ctx, &elbv2.DescribeLoadBalancersInput{Names: []string{"edge"}})
		require.NoError(t, err)
		out, err := lb.DescribeListeners(ctx, &elbv2.DescribeListenersInput{LoadBalancerArn: lbs.LoadBalancers[0].LoadBalancerArn})
		require.NoError(t, err)
		require.Len(t, out.Listeners, 1)
		return out.Listeners[0]
	}
	record := func() (string, r53types.ResourceRecordSet) {
		zones, err := r53.ListHostedZonesByName(ctx, &route53.ListHostedZonesByNameInput{DNSName: aws.String("picklr.test.")})
		require.NoError(t, err)
		zone := aws.ToString(zones.HostedZones[0].Id)
		out, err := r53.ListResourceRecordSets(ctx, &route53.ListResourceRecordSetsInput{HostedZoneId: &zone,
			StartRecordName: aws.String("www.picklr.test."), StartRecordType: r53types.RRTypeA, MaxItems: aws.Int32(1)})
		require.NoError(t, err)
		require.Len(t, out.ResourceRecordSets, 1)
		return zone, out.ResourceRecordSets[0]
	}
	values := func(rs r53types.ResourceRecordSet) []string {
		var out []string
		for _, r := range rs.ResourceRecords {
			out = append(out, aws.ToString(r.Value))
		}
		return out
	}

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(dnsLBConfig, endpoint, `healthCheckPath = "/health"`, "blue", "80",
		`records { "192.0.2.1" }`))
	mustRun(t, dir, "apply", "--auto-approve")
	t.Cleanup(func() { _, _ = run(t, dir, "destroy", "--auto-approve") })
	blueARN := aws.ToString(targetGroup("blue").TargetGroupArn)
	listenerARN := aws.ToString(listener().ListenerArn)
	assert.Equal(t, "/health", aws.ToString(targetGroup("blue").HealthCheckPath))
	out := mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	assert.NotContains(t, out, "ERROR")

	// Record values and TTL, listener port and target, and health checks
	// all change in place.
	writeConfig(t, dir, fmt.Sprintf(dnsLBConfig, endpoint, `healthCheckPath = "/ready"
      healthCheckIntervalSeconds = 10
      healthyThresholdCount = 3
      matcher = "200-299"`, "green", "8080", `ttl = 60
      records { "192.0.2.1"; "192.0.2.2" }`))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "aws:Route53.RecordSet.www.picklr.test. will be updated in-place")
	assert.Contains(t, out, "aws:ELBv2.Listener.http will be updated in-place")
	assert.Contains(t, out, "aws:ELBv2.TargetGroup.blue will be updated in-place")
	assert.NotContains(t, out, "will be replaced")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 3 changed, 0 destroyed")
	blue := targetGroup("blue")
	assert.Equal(t, blueARN, aws.ToString(blue.TargetGroupArn))
	assert.Equal(t, "/ready", aws.ToString(blue.HealthCheckPath))
	assert.EqualValues(t, 10, aws.ToInt32(blue.HealthCheckIntervalSeconds))
	assert.EqualValues(t, 3, aws.ToInt32(blue.HealthyThresholdCount))
	assert.Equal(t, "200-299", aws.ToString(blue.Matcher.HttpCode))
	l := listener()
	assert.Equal(t, listenerARN, aws.ToString(l.ListenerArn))
	assert.EqualValues(t, 8080, aws.ToInt32(l.Port))
	assert.Equal(t, aws.ToString(targetGroup("green").TargetGroupArn), aws.ToString(l.DefaultActions[0].TargetGroupArn))
	zone, rs := record()
	assert.EqualValues(t, 60, aws.ToInt64(rs.TTL))
	assert.ElementsMatch(t, []string{"192.0.2.1", "192.0.2.2"}, values(rs))
	out = mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// Changes made outside Picklr are drift, and apply undoes them.
	_, err = r53.ChangeResourceRecordSets(ctx, &route53.ChangeResourceRecordSetsInput{HostedZoneId: &zone,
		ChangeBatch: &r53types.ChangeBatch{Changes: []r53types.Change{{Action: r53types.ChangeActionUpsert,
			ResourceRecordSet: &r53types.ResourceRecordSet{Name: aws.String("www.picklr.test."), Type: r53types.RRTypeA,
				TTL: aws.Int64(60), ResourceRecords: []r53types.ResourceRecord{{Value: aws.String("198.51.100.9")}}}}}}})
	require.NoError(t, err)
	_, err = lb.ModifyTargetGroup(ctx, &elbv2.ModifyTargetGroupInput{TargetGroupArn: &blueARN, HealthCheckPath: aws.String("/")})
	require.NoError(t, err)
	_, err = lb.ModifyListener(ctx, &elbv2.ModifyListenerInput{ListenerArn: &listenerARN, Port: aws.Int32(9090)})
	require.NoError(t, err)
	out = mustRun(t, dir, "refresh")
	assert.Contains(t, out, "aws:Route53.RecordSet.www.picklr.test.: DRIFTED")
	assert.Contains(t, out, "aws:ELBv2.TargetGroup.blue: DRIFTED")
	assert.Contains(t, out, "aws:ELBv2.Listener.http: DRIFTED")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 3 changed, 0 destroyed")
	_, rs = record()
	assert.ElementsMatch(t, []string{"192.0.2.1", "192.0.2.2"}, values(rs))
	assert.Equal(t, "/ready", aws.ToString(targetGroup("blue").HealthCheckPath))
	assert.EqualValues(t, 8080, aws.ToInt32(listener().Port))
}
