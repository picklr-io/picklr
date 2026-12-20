package aws

import (
	"context"
	"fmt"
	"slices"
	"strconv"

	"github.com/aws/aws-sdk-go-v2/aws"
	elb "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2"
	"github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2/types"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

// Load balancer attribute keys, and AWS's defaults for them.
const (
	lbIdleTimeout        = "idle_timeout.timeout_seconds"
	lbDeletionProtection = "deletion_protection.enabled"
	lbDefaultIdleTimeout = 60
)

// attributes returns the attributes that differ from prior's; a setting
// removed from the configuration goes back to AWS's default.
func (c LoadBalancerConfig) attributes(prior LoadBalancerConfig) []types.LoadBalancerAttribute {
	var attrs []types.LoadBalancerAttribute
	if !equalIntPtr(prior.IdleTimeoutSeconds, c.IdleTimeoutSeconds) {
		idle := lbDefaultIdleTimeout
		if c.IdleTimeoutSeconds != nil {
			idle = *c.IdleTimeoutSeconds
		}
		attrs = append(attrs, types.LoadBalancerAttribute{Key: aws.String(lbIdleTimeout), Value: aws.String(strconv.Itoa(idle))})
	}
	if aws.ToBool(prior.DeletionProtection) != aws.ToBool(c.DeletionProtection) {
		attrs = append(attrs, types.LoadBalancerAttribute{Key: aws.String(lbDeletionProtection),
			Value: aws.String(strconv.FormatBool(aws.ToBool(c.DeletionProtection)))})
	}
	return attrs
}

func equalIntPtr(a, b *int) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// updateLoadBalancer moves a load balancer to other subnets (SetSubnets),
// changes its security groups (SetSecurityGroups) and its idle timeout and
// deletion protection (ModifyLoadBalancerAttributes), keeping its ARN and
// DNS name, so listeners and DNS records that use it keep working.
func (p *Provider) updateLoadBalancer(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired LoadBalancerConfig
	var state LoadBalancerState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	arn := aws.String(state.ARN)
	if !slices.Equal(prior.Subnets, desired.Subnets) {
		if _, err := p.elbv2Client.SetSubnets(ctx, &elb.SetSubnetsInput{LoadBalancerArn: arn, Subnets: desired.Subnets}); err != nil {
			return nil, fmt.Errorf("failed to set load balancer subnets: %w", err)
		}
	}
	if !slices.Equal(prior.SecurityGroups, desired.SecurityGroups) {
		groups := desired.SecurityGroups
		if groups == nil {
			groups = []string{}
		}
		if _, err := p.elbv2Client.SetSecurityGroups(ctx, &elb.SetSecurityGroupsInput{LoadBalancerArn: arn, SecurityGroups: groups}); err != nil {
			return nil, fmt.Errorf("failed to set load balancer security groups: %w", err)
		}
	}
	if attrs := desired.attributes(prior); len(attrs) > 0 {
		if _, err := p.elbv2Client.ModifyLoadBalancerAttributes(ctx, &elb.ModifyLoadBalancerAttributesInput{
			LoadBalancerArn: arn, Attributes: attrs}); err != nil {
			return nil, fmt.Errorf("failed to modify load balancer attributes: %w", err)
		}
	}
	return unchanged(req)
}

// readLoadBalancerInputs reads a load balancer's live subnets and security
// groups (as sets, skipped when configured with references) and, where
// configured, its idle timeout and deletion protection.
func readLoadBalancerInputs(p *Provider, ctx context.Context, arn string, _, inputs map[string]any) (map[string]any, error) {
	out, err := p.elbv2Client.DescribeLoadBalancers(ctx, &elb.DescribeLoadBalancersInput{LoadBalancerArns: []string{arn}})
	if err != nil {
		if ok, ferr := found(err); !ok && ferr == nil {
			return nil, nil
		}
		return nil, err
	}
	if len(out.LoadBalancers) == 0 {
		return nil, nil
	}
	lb := out.LoadBalancers[0]
	live := map[string]any{}
	if !hasReference(inputs["subnets"]) {
		var subnets []string
		for _, az := range lb.AvailabilityZones {
			subnets = append(subnets, aws.ToString(az.SubnetId))
		}
		live["subnets"] = liveList(subnets, inputs["subnets"])
	}
	if !hasReference(inputs["security_groups"]) {
		live["security_groups"] = liveList(lb.SecurityGroups, inputs["security_groups"])
	}
	if inputs["idle_timeout_seconds"] == nil && inputs["deletion_protection"] == nil {
		return live, nil
	}
	attrs, err := p.elbv2Client.DescribeLoadBalancerAttributes(ctx, &elb.DescribeLoadBalancerAttributesInput{LoadBalancerArn: &arn})
	if err != nil {
		return nil, err
	}
	for _, a := range attrs.Attributes {
		v := aws.ToString(a.Value)
		switch aws.ToString(a.Key) {
		case lbIdleTimeout:
			if n, err := strconv.Atoi(v); err == nil && inputs["idle_timeout_seconds"] != nil {
				live["idle_timeout_seconds"] = n
			}
		case lbDeletionProtection:
			if inputs["deletion_protection"] != nil {
				live["deletion_protection"] = v == "true"
			}
		}
	}
	return live, nil
}
