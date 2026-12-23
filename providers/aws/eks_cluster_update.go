package aws

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/eks"
	"github.com/aws/aws-sdk-go-v2/service/eks/types"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

// clusterUpdateWait bounds the wait for an EKS cluster to be ACTIVE: EKS
// runs one cluster update at a time.
const clusterUpdateWait = 40 * time.Minute

// eksLogTypes are the control plane log types EKS knows.
var eksLogTypes = []types.LogType{
	types.LogTypeApi, types.LogTypeAudit, types.LogTypeAuthenticator,
	types.LogTypeControllerManager, types.LogTypeScheduler,
}

// clusterLogging returns the logging setup that enables exactly the given
// log types and disables the others.
func clusterLogging(enabled []string) *types.Logging {
	var on, off []types.LogType
	for _, t := range eksLogTypes {
		if slices.Contains(enabled, string(t)) {
			on = append(on, t)
		} else {
			off = append(off, t)
		}
	}
	var setups []types.LogSetup
	if len(on) > 0 {
		setups = append(setups, types.LogSetup{Types: on, Enabled: aws.Bool(true)})
	}
	if len(off) > 0 {
		setups = append(setups, types.LogSetup{Types: off, Enabled: aws.Bool(false)})
	}
	return &types.Logging{ClusterLogging: setups}
}

// eksClusterNetworkChanges forces a replacement when the cluster's subnets
// or security groups change; its endpoint access changes in place.
func eksClusterNetworkChanges(prior, desired []byte) []string {
	var a, b EKSClusterConfig
	if json.Unmarshal(prior, &a) != nil || json.Unmarshal(desired, &b) != nil {
		return nil
	}
	if !slices.Equal(a.VpcConfig.SubnetIds, b.VpcConfig.SubnetIds) ||
		!slices.Equal(a.VpcConfig.SecurityGroupIds, b.VpcConfig.SecurityGroupIds) {
		return []string{"vpc_config"}
	}
	return nil
}

// updateEKSCluster changes a cluster's endpoint access and control plane
// logging with UpdateClusterConfig, one update at a time, waiting for the
// cluster to be ACTIVE before each. Tags change through its tagger.
func (p *Provider) updateEKSCluster(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired EKSClusterConfig
	var state EKSClusterState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	update := func(input *eks.UpdateClusterConfigInput) error {
		describe := &eks.DescribeClusterInput{Name: &state.Name}
		if err := eks.NewClusterActiveWaiter(p.eksClient).Wait(ctx, describe, clusterUpdateWait); err != nil {
			return fmt.Errorf("cluster did not become active: %w", err)
		}
		input.Name = &state.Name
		if _, err := p.eksClient.UpdateClusterConfig(ctx, input); err != nil {
			return fmt.Errorf("failed to update EKS cluster: %w", err)
		}
		return nil
	}
	pv, dv := prior.VpcConfig, desired.VpcConfig
	if pv.EndpointPublicAccess != dv.EndpointPublicAccess || pv.EndpointPrivateAccess != dv.EndpointPrivateAccess {
		if err := update(&eks.UpdateClusterConfigInput{ResourcesVpcConfig: &types.VpcConfigRequest{
			EndpointPublicAccess:  aws.Bool(dv.EndpointPublicAccess),
			EndpointPrivateAccess: aws.Bool(dv.EndpointPrivateAccess),
		}}); err != nil {
			return nil, err
		}
	}
	if !sameStringSet(prior.EnabledLogTypes, desired.EnabledLogTypes) {
		if err := update(&eks.UpdateClusterConfigInput{Logging: clusterLogging(desired.EnabledLogTypes)}); err != nil {
			return nil, err
		}
	}
	return unchanged(req)
}

// sameStringSet reports whether a and b hold the same strings, in any order.
func sameStringSet(a, b []string) bool {
	a, b = slices.Clone(a), slices.Clone(b)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b)
}

// readEKSClusterInputs reads a cluster's endpoint access (keeping the
// recorded subnets and security groups, which force a replacement) and its
// enabled control plane log types.
func readEKSClusterInputs(p *Provider, ctx context.Context, name string, _, inputs map[string]any) (map[string]any, error) {
	out, err := p.eksClient.DescribeCluster(ctx, &eks.DescribeClusterInput{Name: &name})
	if err != nil {
		if ok, ferr := found(err); !ok && ferr == nil {
			return nil, nil
		}
		return nil, err
	}
	if out.Cluster == nil {
		return nil, nil
	}
	c := out.Cluster
	live := map[string]any{}
	if vc, ok := inputs["vpc_config"].(map[string]any); ok && c.ResourcesVpcConfig != nil {
		merged := map[string]any{}
		for k, v := range vc {
			merged[k] = v
		}
		merged["endpoint_public_access"] = c.ResourcesVpcConfig.EndpointPublicAccess
		merged["endpoint_private_access"] = c.ResourcesVpcConfig.EndpointPrivateAccess
		live["vpc_config"] = merged
	}
	var enabled []string
	if c.Logging != nil {
		for _, setup := range c.Logging.ClusterLogging {
			if aws.ToBool(setup.Enabled) {
				for _, t := range setup.Types {
					enabled = append(enabled, string(t))
				}
			}
		}
	}
	live["enabled_log_types"] = liveList(enabled, inputs["enabled_log_types"])
	return live, nil
}
