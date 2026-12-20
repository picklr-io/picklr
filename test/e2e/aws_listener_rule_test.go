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

// listenerRuleConfig is a listener with a path rule: %[1]s is the emulator
// endpoint, %[2]d the rule's priority, %[3]s its path pattern and %[4]s the
// target group it forwards to.
const listenerRuleConfig = `amends "picklr:/Config.pkl"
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
  }
  loadBalancers {
    new ELBv2.LoadBalancer { name = "edge"; subnets { "ptr://aws:EC2.Subnet/a/id"; "ptr://aws:EC2.Subnet/b/id" } }
  }
  targetGroups {
    new ELBv2.TargetGroup { name = "blue"; port = 80; protocol = "HTTP"; vpcId = "ptr://aws:EC2.Vpc/net/id" }
    new ELBv2.TargetGroup { name = "green"; port = 80; protocol = "HTTP"; vpcId = "ptr://aws:EC2.Vpc/net/id" }
  }
  listeners {
    new ELBv2.Listener {
      name = "http"
      loadBalancerArn = "ptr://aws:ELBv2.LoadBalancer/edge/arn"
      port = 80
      protocol = "HTTP"
      defaultActions { new ELBv2.Action { type = "forward"; targetGroupArn = "ptr://aws:ELBv2.TargetGroup/blue/arn" } }
    }
  }
  listenerRules {
    new ELBv2.ListenerRule {
      name = "api"
      listenerArn = "ptr://aws:ELBv2.Listener/http/arn"
      priority = %[2]d
      conditions { new ELBv2.Condition { field = "path-pattern"; values = new Listing { "%[3]s" } } }
      actions { new ELBv2.Action { type = "forward"; targetGroupArn = "ptr://aws:ELBv2.TargetGroup/%[4]s/arn" } }
    }
  }
}
`

// TestListenerRule_AWS changes a rule's priority, condition and target in
// place, and checks a condition changed outside Picklr is drift that apply
// undoes.
func TestListenerRule_AWS(t *testing.T) {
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
	rule := func() types.Rule {
		lbs, err := lbc.DescribeLoadBalancers(ctx, &elb.DescribeLoadBalancersInput{Names: []string{"edge"}})
		require.NoError(t, err)
		ls, err := lbc.DescribeListeners(ctx, &elb.DescribeListenersInput{LoadBalancerArn: lbs.LoadBalancers[0].LoadBalancerArn})
		require.NoError(t, err)
		rs, err := lbc.DescribeRules(ctx, &elb.DescribeRulesInput{ListenerArn: ls.Listeners[0].ListenerArn})
		require.NoError(t, err)
		for _, r := range rs.Rules {
			if !aws.ToBool(r.IsDefault) {
				return r
			}
		}
		t.Fatal("no rule")
		return types.Rule{}
	}
	tgName := func(arn *string) string {
		out, err := lbc.DescribeTargetGroups(ctx, &elb.DescribeTargetGroupsInput{TargetGroupArns: []string{aws.ToString(arn)}})
		require.NoError(t, err)
		return aws.ToString(out.TargetGroups[0].TargetGroupName)
	}

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(listenerRuleConfig, endpoint, 5, "/api/*", "blue"))
	mustRun(t, dir, "apply", "--auto-approve")
	t.Cleanup(func() { _, _ = run(t, dir, "destroy", "--auto-approve") })
	arn := aws.ToString(rule().RuleArn)
	out := mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	assert.NotContains(t, out, "ERROR")

	// A new priority, path and target change the rule in place.
	writeConfig(t, dir, fmt.Sprintf(listenerRuleConfig, endpoint, 7, "/v2/*", "green"))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "aws:ELBv2.ListenerRule.api will be updated in-place")
	assert.NotContains(t, out, "will be replaced")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	r := rule()
	assert.Equal(t, arn, aws.ToString(r.RuleArn), "same rule")
	assert.Equal(t, "7", aws.ToString(r.Priority))
	assert.Equal(t, []string{"/v2/*"}, r.Conditions[0].Values)
	assert.Equal(t, "green", tgName(r.Actions[0].TargetGroupArn))
	out = mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// A condition changed outside Picklr is drift, and apply restores it.
	_, err = lbc.ModifyRule(ctx, &elb.ModifyRuleInput{RuleArn: aws.String(arn),
		Conditions: []types.RuleCondition{{Field: aws.String("path-pattern"), Values: []string{"/other"}}}})
	require.NoError(t, err)
	out = mustRun(t, dir, "refresh")
	assert.Contains(t, out, "aws:ELBv2.ListenerRule.api: DRIFTED")
	assert.Contains(t, out, "conditions")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	assert.Equal(t, []string{"/v2/*"}, rule().Conditions[0].Values)
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")
}
