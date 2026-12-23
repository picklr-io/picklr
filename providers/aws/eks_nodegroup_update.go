package aws

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/eks"
	"github.com/aws/aws-sdk-go-v2/service/eks/types"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

// nodegroupUpdateWait bounds the wait for a node group to be ACTIVE before
// it can be updated (EKS refuses updates while another one runs).
const nodegroupUpdateWait = 30 * time.Minute

// updateEKSNodeGroup changes a node group's scaling config and Kubernetes
// labels with UpdateNodegroupConfig, adding, changing and removing only the
// labels that differ from the live node group. Tags change through its
// tagger.
func (p *Provider) updateEKSNodeGroup(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired EKSNodeGroupConfig
	var state EKSNodeGroupState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	describe := &eks.DescribeNodegroupInput{ClusterName: &state.ClusterName, NodegroupName: &state.NodeGroupName}
	if err := eks.NewNodegroupActiveWaiter(p.eksClient).Wait(ctx, describe, nodegroupUpdateWait); err != nil {
		return nil, fmt.Errorf("node group did not become active: %w", err)
	}
	live, err := p.eksClient.DescribeNodegroup(ctx, describe)
	if err != nil {
		return nil, fmt.Errorf("failed to read node group: %w", err)
	}
	input := &eks.UpdateNodegroupConfigInput{ClusterName: &state.ClusterName, NodegroupName: &state.NodeGroupName}
	modify := false
	if prior.ScalingConfig != desired.ScalingConfig {
		input.ScalingConfig = &types.NodegroupScalingConfig{
			DesiredSize: aws.Int32(desired.ScalingConfig.DesiredSize),
			MaxSize:     aws.Int32(desired.ScalingConfig.MaxSize),
			MinSize:     aws.Int32(desired.ScalingConfig.MinSize),
		}
		modify = true
	}
	var liveLabels map[string]string
	if live.Nodegroup != nil {
		liveLabels = live.Nodegroup.Labels
	}
	if set, remove := tagChanges(liveLabels, desired.Labels); len(set) > 0 || len(remove) > 0 {
		input.Labels = &types.UpdateLabelsPayload{RemoveLabels: remove}
		if len(set) > 0 {
			input.Labels.AddOrUpdateLabels = set
		}
		modify = true
	}
	if modify {
		if _, err := p.eksClient.UpdateNodegroupConfig(ctx, input); err != nil {
			return nil, fmt.Errorf("failed to update node group: %w", err)
		}
	}
	return unchanged(req)
}

// readEKSNodeGroupInputs reads a node group's scaling config and labels.
func readEKSNodeGroupInputs(p *Provider, ctx context.Context, _ string, state, inputs map[string]any) (map[string]any, error) {
	s := stateAttrs(state)
	out, err := p.eksClient.DescribeNodegroup(ctx, &eks.DescribeNodegroupInput{ClusterName: aws.String(s.get("clusterName")), NodegroupName: aws.String(s.get("nodeGroupName"))})
	if err != nil {
		if ok, ferr := found(err); !ok && ferr == nil {
			return nil, nil
		}
		return nil, err
	}
	if out.Nodegroup == nil {
		return nil, nil
	}
	ng := out.Nodegroup
	live := map[string]any{}
	if sc := ng.ScalingConfig; sc != nil {
		live["scaling_config"] = map[string]any{
			"desired_size": aws.ToInt32(sc.DesiredSize),
			"max_size":     aws.ToInt32(sc.MaxSize),
			"min_size":     aws.ToInt32(sc.MinSize),
		}
	}
	if len(ng.Labels) > 0 || inputs["labels"] != nil {
		labels := map[string]any{}
		keys := make([]string, 0, len(ng.Labels))
		for k := range ng.Labels {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			labels[k] = ng.Labels[k]
		}
		live["labels"] = labels
	}
	return live, nil
}
