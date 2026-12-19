package aws

import (
	"context"
	"fmt"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/autoscaling"
	autoscalingtypes "github.com/aws/aws-sdk-go-v2/service/autoscaling/types"
	"github.com/aws/aws-sdk-go-v2/service/ecs"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

// In-place updates and drift readers for capacity: Auto Scaling groups and
// ECS services.
func init() {
	inPlaceUpdaters["aws:AutoScaling.AutoScalingGroup"] = inPlaceUpdater{
		attrs:  attrSet("min_size", "max_size", "desired_capacity", "launch_template", "vpc_zone_identifier"),
		update: (*Provider).updateAutoScalingGroup,
	}
	inputReaders["aws:AutoScaling.AutoScalingGroup"] = readAutoScalingGroupInputs
	inPlaceUpdaters["aws:ECS.Service"] = inPlaceUpdater{
		attrs:  attrSet("desired_count", "task_definition", "network_configuration"),
		update: (*Provider).updateService,
	}
	inputReaders["aws:ECS.Service"] = readServiceInputs
}

func (p *Provider) updateAutoScalingGroup(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired AutoScalingGroupConfig
	var state AutoScalingGroupState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	in := &autoscaling.UpdateAutoScalingGroupInput{
		AutoScalingGroupName: &state.Name,
		MinSize:              aws.Int32(int32(desired.MinSize)),
		MaxSize:              aws.Int32(int32(desired.MaxSize)),
		VPCZoneIdentifier:    desired.VPCZoneIdentifier,
	}
	if desired.DesiredCapacity != nil {
		in.DesiredCapacity = aws.Int32(int32(*desired.DesiredCapacity))
	}
	if desired.LaunchTemplate.LaunchTemplateName != nil {
		in.LaunchTemplate = &autoscalingtypes.LaunchTemplateSpecification{
			LaunchTemplateName: desired.LaunchTemplate.LaunchTemplateName,
			Version:            aws.String("$Latest"),
		}
	}
	if _, err := p.autoscalingClient.UpdateAutoScalingGroup(ctx, in); err != nil {
		return nil, fmt.Errorf("failed to update auto scaling group: %w", err)
	}
	return unchanged(req)
}

func readAutoScalingGroupInputs(p *Provider, ctx context.Context, name string, _, inputs map[string]any) (map[string]any, error) {
	out, err := p.autoscalingClient.DescribeAutoScalingGroups(ctx, &autoscaling.DescribeAutoScalingGroupsInput{AutoScalingGroupNames: []string{name}})
	if err != nil {
		return nil, err
	}
	if len(out.AutoScalingGroups) == 0 {
		return nil, nil
	}
	g := out.AutoScalingGroups[0]
	live := map[string]any{
		"min_size": aws.ToInt32(g.MinSize),
		"max_size": aws.ToInt32(g.MaxSize),
	}
	// Without a configured desired capacity AWS picks one; don't compare it.
	if inputs["desired_capacity"] != nil {
		live["desired_capacity"] = aws.ToInt32(g.DesiredCapacity)
	}
	return live, nil
}

func (p *Provider) updateService(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired ServiceConfig
	var state ServiceState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	service := state.ARN
	if service == "" {
		service = state.Name
	}
	in := &ecs.UpdateServiceInput{
		Service:              &service,
		Cluster:              serviceCluster(state),
		DesiredCount:         aws.Int32(int32(desired.DesiredCount)),
		TaskDefinition:       &desired.TaskDefinition,
		NetworkConfiguration: serviceNetwork(desired.NetworkConfiguration),
	}
	if in.Cluster == nil {
		in.Cluster = &desired.Cluster
	}
	if _, err := p.ecsClient.UpdateService(ctx, in); err != nil {
		return nil, fmt.Errorf("failed to update service: %w", err)
	}
	return unchanged(req)
}

func readServiceInputs(p *Provider, ctx context.Context, _ string, state, inputs map[string]any) (map[string]any, error) {
	s := ServiceState{Name: stateAttrs(state).get("name"), ARN: stateAttrs(state).get("arn"), Cluster: stateAttrs(state).get("cluster")}
	service := s.ARN
	if service == "" {
		service = s.Name
	}
	cluster := serviceCluster(s)
	if cluster == nil {
		if c, _ := inputs["cluster"].(string); c != "" {
			cluster = &c
		}
	}
	out, err := p.ecsClient.DescribeServices(ctx, &ecs.DescribeServicesInput{Cluster: cluster, Services: []string{service}})
	if err != nil {
		return nil, err
	}
	if len(out.Services) == 0 {
		return nil, nil
	}
	svc := out.Services[0]
	live := map[string]any{"desired_count": svc.DesiredCount}
	// The configuration may name the task definition by family or
	// family:revision; compare only full ARNs.
	if recorded, _ := inputs["task_definition"].(string); strings.HasPrefix(recorded, "arn:") {
		live["task_definition"] = aws.ToString(svc.TaskDefinition)
	}
	return live, nil
}
