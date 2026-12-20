package aws

import (
	"context"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/redshift"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

// redshiftModifyTimeout bounds the wait for a cluster to be available before
// it is modified; Redshift rejects changes while a cluster is resizing.
const redshiftModifyTimeout = 60 * time.Minute

// updateRedshiftCluster resizes a cluster (node type, node count, cluster
// type) and changes its master password with ModifyCluster. A resize keeps
// the cluster's data and endpoint; Redshift makes the cluster read-only while
// it runs. Tags change through the cluster's tagger (see withTags).
func (p *Provider) updateRedshiftCluster(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired RedshiftClusterConfig
	var state RedshiftClusterState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	id := state.Identifier
	input := &redshift.ModifyClusterInput{ClusterIdentifier: &id}
	resize := prior.NodeType != desired.NodeType || prior.ClusterType != desired.ClusterType ||
		prior.NumberOfNodes != desired.NumberOfNodes
	if resize {
		input.NodeType = aws.String(desired.NodeType)
		input.ClusterType = aws.String(desired.ClusterType)
		if desired.ClusterType == "multi-node" && desired.NumberOfNodes > 0 {
			input.NumberOfNodes = aws.Int32(desired.NumberOfNodes)
		}
	}
	if prior.MasterUserPassword != desired.MasterUserPassword {
		input.MasterUserPassword = aws.String(desired.MasterUserPassword)
	}
	if !resize && input.MasterUserPassword == nil {
		return unchanged(req)
	}
	err := redshift.NewClusterAvailableWaiter(p.redshiftClient).Wait(ctx,
		&redshift.DescribeClustersInput{ClusterIdentifier: &id}, redshiftModifyTimeout)
	if err != nil {
		return nil, fmt.Errorf("failed to wait for cluster %s to be available: %w", id, err)
	}
	if _, err := p.redshiftClient.ModifyCluster(ctx, input); err != nil {
		return nil, fmt.Errorf("failed to modify cluster: %w", err)
	}
	return unchanged(req)
}

// readRedshiftClusterInputs reads a cluster's live node type, cluster type
// and, where configured, node count. A resize in progress reports its target.
func readRedshiftClusterInputs(p *Provider, ctx context.Context, id string, _, inputs map[string]any) (map[string]any, error) {
	out, err := p.redshiftClient.DescribeClusters(ctx, &redshift.DescribeClustersInput{ClusterIdentifier: &id})
	if err != nil {
		if ok, ferr := found(err); !ok && ferr == nil {
			return nil, nil
		}
		return nil, err
	}
	if len(out.Clusters) == 0 {
		return nil, nil
	}
	c := out.Clusters[0]
	nodeType, nodes := aws.ToString(c.NodeType), aws.ToInt32(c.NumberOfNodes)
	if pm := c.PendingModifiedValues; pm != nil {
		if pm.NodeType != nil {
			nodeType = *pm.NodeType
		}
		if pm.NumberOfNodes != nil {
			nodes = *pm.NumberOfNodes
		}
	}
	clusterType := "single-node"
	if nodes > 1 {
		clusterType = "multi-node"
	}
	live := map[string]any{"node_type": nodeType, "cluster_type": clusterType}
	if inputs["number_of_nodes"] != nil {
		live["number_of_nodes"] = nodes
	}
	return live, nil
}
