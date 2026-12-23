package aws

import (
	"context"
	"fmt"
	"slices"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/elasticache"
	"github.com/aws/aws-sdk-go-v2/service/elasticache/types"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

// updateReplicationGroup changes a replication group's settings with
// ModifyReplicationGroup, applied immediately, sending only what changed.
// A removed parameter group, engine version, snapshot window or security
// groups are left as they are: ElastiCache can't unset them. Tags change
// through its tagger.
func (p *Provider) updateReplicationGroup(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired ReplicationGroupConfig
	var state ReplicationGroupState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	input := &elasticache.ModifyReplicationGroupInput{
		ReplicationGroupId: aws.String(state.ReplicationGroupId),
		ApplyImmediately:   aws.Bool(true),
	}
	changed := false
	setString := func(prior, desired string, field **string) {
		if desired != "" && desired != prior {
			*field = aws.String(desired)
			changed = true
		}
	}
	setString(prior.ReplicationGroupDescription, desired.ReplicationGroupDescription, &input.ReplicationGroupDescription)
	setString(prior.NodeType, desired.NodeType, &input.CacheNodeType)
	setString(prior.EngineVersion, desired.EngineVersion, &input.EngineVersion)
	setString(prior.SnapshotWindow, desired.SnapshotWindow, &input.SnapshotWindow)
	setString(prior.ParameterGroupName, desired.ParameterGroupName, &input.CacheParameterGroupName)
	if prior.AutomaticFailoverEnabled != desired.AutomaticFailoverEnabled {
		input.AutomaticFailoverEnabled = aws.Bool(desired.AutomaticFailoverEnabled)
		changed = true
	}
	if prior.MultiAzEnabled != desired.MultiAzEnabled {
		input.MultiAZEnabled = aws.Bool(desired.MultiAzEnabled)
		changed = true
	}
	if desired.SnapshotRetentionLimit != nil && aws.ToInt32(prior.SnapshotRetentionLimit) != *desired.SnapshotRetentionLimit {
		input.SnapshotRetentionLimit = desired.SnapshotRetentionLimit
		changed = true
	}
	if len(desired.SecurityGroupIds) > 0 && !slices.Equal(prior.SecurityGroupIds, desired.SecurityGroupIds) {
		input.SecurityGroupIds = desired.SecurityGroupIds
		changed = true
	}
	if changed {
		if _, err := p.elasticacheClient.ModifyReplicationGroup(ctx, input); err != nil {
			return nil, fmt.Errorf("failed to modify replication group: %w", err)
		}
	}
	return unchanged(req)
}

// readReplicationGroupInputs reads a replication group's description, node
// type, failover and Multi-AZ settings, and its snapshot settings when
// configured.
func readReplicationGroupInputs(p *Provider, ctx context.Context, id string, _, inputs map[string]any) (map[string]any, error) {
	out, err := p.elasticacheClient.DescribeReplicationGroups(ctx, &elasticache.DescribeReplicationGroupsInput{ReplicationGroupId: aws.String(id)})
	if err != nil {
		if ok, ferr := found(err); !ok && ferr == nil {
			return nil, nil
		}
		return nil, err
	}
	if len(out.ReplicationGroups) == 0 {
		return nil, nil
	}
	g := out.ReplicationGroups[0]
	live := map[string]any{
		"replication_group_description": aws.ToString(g.Description),
		"automatic_failover_enabled": g.AutomaticFailover == types.AutomaticFailoverStatusEnabled ||
			g.AutomaticFailover == types.AutomaticFailoverStatusEnabling,
		"multi_az_enabled": g.MultiAZ == types.MultiAZStatusEnabled,
	}
	if g.CacheNodeType != nil {
		live["node_type"] = aws.ToString(g.CacheNodeType)
	}
	if inputs["snapshot_retention_limit"] != nil && g.SnapshotRetentionLimit != nil {
		live["snapshot_retention_limit"] = *g.SnapshotRetentionLimit
	}
	if inputs["snapshot_window"] != nil && g.SnapshotWindow != nil {
		live["snapshot_window"] = aws.ToString(g.SnapshotWindow)
	}
	return live, nil
}
