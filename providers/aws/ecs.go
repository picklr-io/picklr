package aws

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/aws/aws-sdk-go-v2/service/ecs"
	"github.com/aws/aws-sdk-go-v2/service/ecs/types"
	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

type ClusterConfig struct {
	ClusterName       string                 `json:"cluster_name"`
	ContainerInsights string                 `json:"container_insights"`
	CapacityProviders []string               `json:"capacity_providers"`
	DefaultStrategy   []CapacityProviderItem `json:"default_capacity_provider_strategy"`
}

// CapacityProviderItem is one entry of a capacity provider strategy.
type CapacityProviderItem struct {
	CapacityProvider string `json:"capacity_provider"`
	Weight           int32  `json:"weight"`
	Base             int32  `json:"base"`
}

type ClusterState struct {
	Name string `json:"name"`
	ARN  string `json:"arn"`
}

type TaskDefinitionConfig struct {
	Family               string                `json:"family"`
	NetworkMode          string                `json:"network_mode"`
	Cpu                  string                `json:"cpu"`
	Memory               string                `json:"memory"`
	ContainerDefinitions []ContainerDefinition `json:"container_definitions"`
}

type ContainerDefinition struct {
	Name         string        `json:"name"`
	Image        string        `json:"image"`
	Cpu          int           `json:"cpu"`
	Memory       int           `json:"memory"`
	PortMappings []PortMapping `json:"portMappings"`
}

type PortMapping struct {
	ContainerPort int    `json:"containerPort"`
	HostPort      int    `json:"hostPort"`
	Protocol      string `json:"protocol"`
}

type TaskDefinitionState struct {
	ARN    string `json:"arn"`
	Family string `json:"family"`
}

type ServiceConfig struct {
	ServiceName          string                `json:"service_name"`
	Cluster              string                `json:"cluster"`
	TaskDefinition       string                `json:"task_definition"`
	DesiredCount         int                   `json:"desired_count"`
	LaunchType           string                `json:"launch_type"`
	NetworkConfiguration *NetworkConfiguration `json:"network_configuration"`
	LoadBalancers        []LoadBalancer        `json:"load_balancers"`
}

type NetworkConfiguration struct {
	Subnets        []string `json:"subnets"`
	SecurityGroups []string `json:"security_groups"`
	AssignPublicIp bool     `json:"assign_public_ip"`
}

type LoadBalancer struct {
	TargetGroupArn string `json:"target_group_arn"`
	ContainerName  string `json:"container_name"`
	ContainerPort  int    `json:"container_port"`
}

type ServiceState struct {
	Name    string `json:"name"`
	ARN     string `json:"arn"`
	Cluster string `json:"cluster,omitempty"`
}

// serviceCluster returns the cluster a service belongs to: the recorded one,
// else the one in a long-format service ARN (…:service/<cluster>/<name>).
func serviceCluster(s ServiceState) *string {
	if s.Cluster != "" {
		return &s.Cluster
	}
	if i := strings.Index(s.ARN, ":service/"); i >= 0 {
		if parts := strings.Split(s.ARN[i+len(":service/"):], "/"); len(parts) == 2 {
			return &parts[0]
		}
	}
	return nil
}

func (p *Provider) applyCluster(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	if req.DesiredConfigJson == nil {
		var prior ClusterState
		if err := json.Unmarshal(req.PriorStateJson, &prior); err != nil {
			return nil, fmt.Errorf("failed to unmarshal prior state: %w", err)
		}
		if prior.Name != "" {
			_, err := p.ecsClient.DeleteCluster(ctx, &ecs.DeleteClusterInput{
				Cluster: &prior.Name,
			})
			if err != nil {
				return nil, fmt.Errorf("failed to delete cluster: %w", err)
			}
		}
		return &pb.ApplyResponse{}, nil
	}

	var desired ClusterConfig
	if err := decodeDesired(req.DesiredConfigJson, &desired); err != nil {
		return nil, fmt.Errorf("failed to unmarshal desired: %w", err)
	}

	resp, err := p.ecsClient.CreateCluster(ctx, &ecs.CreateClusterInput{
		ClusterName:                     &desired.ClusterName,
		Settings:                        desired.settings(),
		CapacityProviders:               desired.CapacityProviders,
		DefaultCapacityProviderStrategy: desired.strategy(),
	})
	if err != nil {
		return nil, fmt.Errorf("failed to create cluster: %w", err)
	}

	newState := ClusterState{
		Name: *resp.Cluster.ClusterName,
		ARN:  *resp.Cluster.ClusterArn,
	}
	stateJSON, _ := json.Marshal(newState)

	return &pb.ApplyResponse{NewStateJson: stateJSON}, nil
}

func (p *Provider) applyTaskDefinition(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	if req.DesiredConfigJson == nil {
		var prior TaskDefinitionState
		if err := json.Unmarshal(req.PriorStateJson, &prior); err != nil {
			return nil, fmt.Errorf("failed to unmarshal prior state: %w", err)
		}
		if prior.ARN != "" {
			_, err := p.ecsClient.DeregisterTaskDefinition(ctx, &ecs.DeregisterTaskDefinitionInput{
				TaskDefinition: &prior.ARN,
			})
			if err != nil {
				return nil, fmt.Errorf("failed to deregister task definition: %w", err)
			}
		}
		return &pb.ApplyResponse{}, nil
	}

	var desired TaskDefinitionConfig
	if err := decodeDesired(req.DesiredConfigJson, &desired); err != nil {
		return nil, fmt.Errorf("failed to unmarshal desired: %w", err)
	}

	var containerDefs []types.ContainerDefinition
	for _, c := range desired.ContainerDefinitions {
		var mappings []types.PortMapping
		for _, m := range c.PortMappings {
			mappings = append(mappings, types.PortMapping{
				ContainerPort: func(i int32) *int32 { return &i }(int32(m.ContainerPort)),
				HostPort:      func(i int32) *int32 { return &i }(int32(m.HostPort)),
				Protocol:      types.TransportProtocol(m.Protocol),
			})
		}
		containerDefs = append(containerDefs, types.ContainerDefinition{
			Name:         &c.Name,
			Image:        &c.Image,
			Cpu:          int32(c.Cpu),
			Memory:       func(i int32) *int32 { return &i }(int32(c.Memory)),
			PortMappings: mappings,
		})
	}

	resp, err := p.ecsClient.RegisterTaskDefinition(ctx, &ecs.RegisterTaskDefinitionInput{
		Family:                  &desired.Family,
		ContainerDefinitions:    containerDefs,
		NetworkMode:             types.NetworkMode(desired.NetworkMode),
		Cpu:                     &desired.Cpu,
		Memory:                  &desired.Memory,
		RequiresCompatibilities: []types.Compatibility{types.CompatibilityFargate}, // Default assumption
	})
	if err != nil {
		return nil, fmt.Errorf("failed to register task definition: %w", err)
	}

	newState := TaskDefinitionState{
		ARN:    *resp.TaskDefinition.TaskDefinitionArn,
		Family: *resp.TaskDefinition.Family,
	}
	stateJSON, _ := json.Marshal(newState)

	return &pb.ApplyResponse{NewStateJson: stateJSON}, nil
}

func (p *Provider) applyService(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	if req.DesiredConfigJson == nil {
		var prior ServiceState
		if err := json.Unmarshal(req.PriorStateJson, &prior); err != nil {
			return nil, fmt.Errorf("failed to unmarshal prior state: %w", err)
		}
		if prior.Name != "" {
			// Cluster name is needed for deletion, we might need to store it in state or pass it differently.
			// Simplified: Assuming we can find it or it's not strictly required if we destroy cluster.
			_, err := p.ecsClient.DeleteService(ctx, &ecs.DeleteServiceInput{
				Service: &prior.Name,
				Cluster: serviceCluster(prior),
				Force:   func(b bool) *bool { return &b }(true),
			})
			if err != nil {
				return nil, fmt.Errorf("failed to delete service: %w", err)
			}
		}
		return &pb.ApplyResponse{}, nil
	}

	var desired ServiceConfig
	if err := decodeDesired(req.DesiredConfigJson, &desired); err != nil {
		return nil, fmt.Errorf("failed to unmarshal desired: %w", err)
	}

	input := &ecs.CreateServiceInput{
		ServiceName:    &desired.ServiceName,
		Cluster:        &desired.Cluster,
		TaskDefinition: &desired.TaskDefinition,
		DesiredCount:   func(i int32) *int32 { return &i }(int32(desired.DesiredCount)),
		LaunchType:     types.LaunchType(desired.LaunchType),
	}

	input.NetworkConfiguration = serviceNetwork(desired.NetworkConfiguration)

	if len(desired.LoadBalancers) > 0 {
		var lbs []types.LoadBalancer
		for _, lb := range desired.LoadBalancers {
			lbs = append(lbs, types.LoadBalancer{
				TargetGroupArn: &lb.TargetGroupArn,
				ContainerName:  &lb.ContainerName,
				ContainerPort:  func(i int32) *int32 { return &i }(int32(lb.ContainerPort)),
			})
		}
		input.LoadBalancers = lbs
	}

	resp, err := p.ecsClient.CreateService(ctx, input)
	if err != nil {
		return nil, fmt.Errorf("failed to create service: %w", err)
	}

	newState := ServiceState{
		Name:    *resp.Service.ServiceName,
		ARN:     *resp.Service.ServiceArn,
		Cluster: desired.Cluster,
	}
	stateJSON, _ := json.Marshal(newState)

	return &pb.ApplyResponse{NewStateJson: stateJSON}, nil
}

// serviceNetwork is the awsvpc network configuration for a service; nil when
// none is configured.
func serviceNetwork(n *NetworkConfiguration) *types.NetworkConfiguration {
	if n == nil {
		return nil
	}
	assignPublic := types.AssignPublicIpDisabled
	if n.AssignPublicIp {
		assignPublic = types.AssignPublicIpEnabled
	}
	return &types.NetworkConfiguration{
		AwsvpcConfiguration: &types.AwsVpcConfiguration{
			Subnets:        n.Subnets,
			SecurityGroups: n.SecurityGroups,
			AssignPublicIp: assignPublic,
		},
	}
}
