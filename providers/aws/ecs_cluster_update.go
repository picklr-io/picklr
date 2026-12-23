package aws

import (
	"context"
	"fmt"
	"slices"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	ecstypes "github.com/aws/aws-sdk-go-v2/service/ecs/types"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

// settings returns the cluster settings to send: Container Insights when
// configured.
func (c ClusterConfig) settings() []ecstypes.ClusterSetting {
	if c.ContainerInsights == "" {
		return nil
	}
	return []ecstypes.ClusterSetting{{Name: ecstypes.ClusterSettingNameContainerInsights, Value: aws.String(c.ContainerInsights)}}
}

// strategy returns the default capacity provider strategy to send.
func (c ClusterConfig) strategy() []ecstypes.CapacityProviderStrategyItem {
	var items []ecstypes.CapacityProviderStrategyItem
	for _, i := range c.DefaultStrategy {
		items = append(items, ecstypes.CapacityProviderStrategyItem{
			CapacityProvider: aws.String(i.CapacityProvider), Weight: i.Weight, Base: i.Base,
		})
	}
	return items
}

// updateECSCluster changes a cluster's Container Insights setting with
// UpdateCluster and its capacity providers and default strategy with
// PutClusterCapacityProviders, keeping its services and tasks. Removing
// Container Insights from the configuration leaves the setting as it is.
func (p *Provider) updateECSCluster(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired ClusterConfig
	var state ClusterState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	if desired.ContainerInsights != "" && desired.ContainerInsights != prior.ContainerInsights {
		if _, err := p.ecsClient.UpdateCluster(ctx, &ecs.UpdateClusterInput{Cluster: aws.String(state.Name), Settings: desired.settings()}); err != nil {
			return nil, fmt.Errorf("failed to update cluster settings: %w", err)
		}
	}
	if !slices.Equal(prior.CapacityProviders, desired.CapacityProviders) || !slices.Equal(prior.DefaultStrategy, desired.DefaultStrategy) {
		input := &ecs.PutClusterCapacityProvidersInput{
			Cluster:                         aws.String(state.Name),
			CapacityProviders:               desired.CapacityProviders,
			DefaultCapacityProviderStrategy: desired.strategy(),
		}
		if input.CapacityProviders == nil {
			input.CapacityProviders = []string{}
		}
		if input.DefaultCapacityProviderStrategy == nil {
			input.DefaultCapacityProviderStrategy = []ecstypes.CapacityProviderStrategyItem{}
		}
		if _, err := p.ecsClient.PutClusterCapacityProviders(ctx, input); err != nil {
			return nil, fmt.Errorf("failed to set cluster capacity providers: %w", err)
		}
	}
	return unchanged(req)
}

// readECSClusterInputs reads a cluster's Container Insights setting (when
// configured), capacity providers and default strategy.
func readECSClusterInputs(p *Provider, ctx context.Context, arn string, _, inputs map[string]any) (map[string]any, error) {
	out, err := p.ecsClient.DescribeClusters(ctx, &ecs.DescribeClustersInput{Clusters: []string{arn}, Include: []ecstypes.ClusterField{ecstypes.ClusterFieldSettings}})
	if err != nil {
		return nil, err
	}
	if len(out.Clusters) == 0 || aws.ToString(out.Clusters[0].Status) == "INACTIVE" {
		return nil, nil
	}
	c := out.Clusters[0]
	live := map[string]any{}
	if inputs["container_insights"] != nil {
		for _, s := range c.Settings {
			if s.Name == ecstypes.ClusterSettingNameContainerInsights {
				live["container_insights"] = aws.ToString(s.Value)
			}
		}
	}
	live["capacity_providers"] = liveList(c.CapacityProviders, inputs["capacity_providers"])
	if len(c.DefaultCapacityProviderStrategy) == 0 && inputs["default_capacity_provider_strategy"] == nil {
		live["default_capacity_provider_strategy"] = nil
	} else {
		var items []CapacityProviderItem
		for _, i := range c.DefaultCapacityProviderStrategy {
			items = append(items, CapacityProviderItem{CapacityProvider: aws.ToString(i.CapacityProvider), Weight: i.Weight, Base: i.Base})
		}
		var list []any
		if err := remarshal(items, &list); err != nil {
			return nil, err
		}
		live["default_capacity_provider_strategy"] = list
	}
	return live, nil
}
