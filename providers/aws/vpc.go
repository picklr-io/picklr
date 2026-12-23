package aws

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"
	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

type VpcConfig struct {
	CidrBlock          string            `json:"cidr_block"`
	EnableDnsSupport   *bool             `json:"enable_dns_support"`
	EnableDnsHostnames *bool             `json:"enable_dns_hostnames"`
	Tags               map[string]string `json:"tags"`
}

type VpcState struct {
	ID        string `json:"id"`
	CidrBlock string `json:"cidrBlock"`
}

type SubnetConfig struct {
	VpcID               string            `json:"vpc_id"`
	CidrBlock           string            `json:"cidr_block"`
	AvailabilityZone    string            `json:"availability_zone"`
	MapPublicIpOnLaunch bool              `json:"map_public_ip_on_launch"`
	Tags                map[string]string `json:"tags"`
}

type SubnetState struct {
	ID    string `json:"id"`
	VpcID string `json:"vpcId"`
}

type SecurityGroupConfig struct {
	Name        string              `json:"name"`
	Description string              `json:"description"`
	VpcID       string              `json:"vpc_id"`
	Ingress     []SecurityGroupRule `json:"ingress"`
	Egress      []SecurityGroupRule `json:"egress"`
}

type SecurityGroupRule struct {
	FromPort   int      `json:"fromPort"`
	ToPort     int      `json:"toPort"`
	Protocol   string   `json:"protocol"`
	CidrBlocks []string `json:"cidrBlocks"`
}

type SecurityGroupState struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func (p *Provider) applyVpc(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	if req.DesiredConfigJson == nil {
		var prior VpcState
		if err := json.Unmarshal(req.PriorStateJson, &prior); err != nil {
			return nil, fmt.Errorf("failed to unmarshal prior state: %w", err)
		}
		if prior.ID != "" {
			_, err := p.ec2Client.DeleteVpc(ctx, &ec2.DeleteVpcInput{VpcId: &prior.ID})
			if err != nil {
				return nil, fmt.Errorf("failed to delete VPC: %w", err)
			}
		}
		return &pb.ApplyResponse{}, nil
	}

	var desired VpcConfig
	if err := decodeDesired(req.DesiredConfigJson, &desired); err != nil {
		return nil, fmt.Errorf("failed to unmarshal desired: %w", err)
	}

	resp, err := p.ec2Client.CreateVpc(ctx, &ec2.CreateVpcInput{
		CidrBlock: &desired.CidrBlock,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to create VPC: %w", err)
	}

	if len(desired.Tags) > 0 {
		var tags []types.Tag
		for k, v := range desired.Tags {
			tags = append(tags, types.Tag{Key: &k, Value: &v})
		}
		_, _ = p.ec2Client.CreateTags(ctx, &ec2.CreateTagsInput{
			Resources: []string{*resp.Vpc.VpcId},
			Tags:      tags,
		})
	}

	if err := p.setVpcDNS(ctx, *resp.Vpc.VpcId, VpcConfig{}, desired); err != nil {
		return nil, err
	}

	newState := VpcState{
		ID:        *resp.Vpc.VpcId,
		CidrBlock: *resp.Vpc.CidrBlock,
	}
	stateJSON, _ := json.Marshal(newState)

	return &pb.ApplyResponse{NewStateJson: stateJSON}, nil
}

func (p *Provider) applySubnet(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	if req.DesiredConfigJson == nil {
		var prior SubnetState
		if err := json.Unmarshal(req.PriorStateJson, &prior); err != nil {
			return nil, fmt.Errorf("failed to unmarshal prior state: %w", err)
		}
		if prior.ID != "" {
			_, err := p.ec2Client.DeleteSubnet(ctx, &ec2.DeleteSubnetInput{SubnetId: &prior.ID})
			if err != nil {
				return nil, fmt.Errorf("failed to delete subnet: %w", err)
			}
		}
		return &pb.ApplyResponse{}, nil
	}

	var desired SubnetConfig
	if err := decodeDesired(req.DesiredConfigJson, &desired); err != nil {
		return nil, fmt.Errorf("failed to unmarshal desired: %w", err)
	}

	input := &ec2.CreateSubnetInput{
		VpcId:     &desired.VpcID,
		CidrBlock: &desired.CidrBlock,
	}
	if desired.AvailabilityZone != "" {
		input.AvailabilityZone = &desired.AvailabilityZone
	}

	resp, err := p.ec2Client.CreateSubnet(ctx, input)
	if err != nil {
		return nil, fmt.Errorf("failed to create subnet: %w", err)
	}

	if len(desired.Tags) > 0 {
		var tags []types.Tag
		for k, v := range desired.Tags {
			tags = append(tags, types.Tag{Key: &k, Value: &v})
		}
		_, _ = p.ec2Client.CreateTags(ctx, &ec2.CreateTagsInput{
			Resources: []string{*resp.Subnet.SubnetId},
			Tags:      tags,
		})
	}

	if desired.MapPublicIpOnLaunch {
		_, _ = p.ec2Client.ModifySubnetAttribute(ctx, &ec2.ModifySubnetAttributeInput{
			SubnetId:            resp.Subnet.SubnetId,
			MapPublicIpOnLaunch: &types.AttributeBooleanValue{Value: func(b bool) *bool { return &b }(true)},
		})
	}

	newState := SubnetState{
		ID:    *resp.Subnet.SubnetId,
		VpcID: *resp.Subnet.VpcId,
	}
	stateJSON, _ := json.Marshal(newState)

	return &pb.ApplyResponse{NewStateJson: stateJSON}, nil
}

func (p *Provider) applySecurityGroup(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	if req.DesiredConfigJson == nil {
		var prior SecurityGroupState
		if err := json.Unmarshal(req.PriorStateJson, &prior); err != nil {
			return nil, fmt.Errorf("failed to unmarshal prior state: %w", err)
		}
		if prior.ID != "" {
			_, err := p.ec2Client.DeleteSecurityGroup(ctx, &ec2.DeleteSecurityGroupInput{GroupId: &prior.ID})
			if err != nil {
				return nil, fmt.Errorf("failed to delete SG: %w", err)
			}
		}
		return &pb.ApplyResponse{}, nil
	}

	var desired SecurityGroupConfig
	if err := decodeDesired(req.DesiredConfigJson, &desired); err != nil {
		return nil, fmt.Errorf("failed to unmarshal desired: %w", err)
	}

	input := &ec2.CreateSecurityGroupInput{
		GroupName:   &desired.Name,
		Description: &desired.Description,
	}
	if desired.VpcID != "" {
		input.VpcId = &desired.VpcID
	}

	resp, err := p.ec2Client.CreateSecurityGroup(ctx, input)
	if err != nil {
		return nil, fmt.Errorf("failed to create SG: %w", err)
	}
	groupID := *resp.GroupId

	if err := p.setSecurityGroupRules(ctx, groupID, false, nil, rulePermissions(desired.Ingress)); err != nil {
		return nil, err
	}
	if err := p.setSecurityGroupRules(ctx, groupID, true, egressPermissions(nil), egressPermissions(desired.Egress)); err != nil {
		return nil, err
	}

	newState := SecurityGroupState{
		ID:   groupID,
		Name: desired.Name,
	}
	stateJSON, _ := json.Marshal(newState)

	return &pb.ApplyResponse{NewStateJson: stateJSON}, nil
}

// InternetGateway
type InternetGatewayConfig struct {
	VpcID string            `json:"vpc_id"`
	Tags  map[string]string `json:"tags"`
}

type InternetGatewayState struct {
	ID    string `json:"id"`
	VpcID string `json:"vpcId"`
}

func (p *Provider) applyInternetGateway(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	if req.DesiredConfigJson == nil {
		var prior InternetGatewayState
		if err := json.Unmarshal(req.PriorStateJson, &prior); err != nil {
			return nil, fmt.Errorf("failed to unmarshal prior: %w", err)
		}
		if prior.ID != "" {
			// Detach first
			if prior.VpcID != "" {
				_, _ = p.ec2Client.DetachInternetGateway(ctx, &ec2.DetachInternetGatewayInput{
					InternetGatewayId: &prior.ID,
					VpcId:             &prior.VpcID,
				})
			}
			_, err := p.ec2Client.DeleteInternetGateway(ctx, &ec2.DeleteInternetGatewayInput{InternetGatewayId: &prior.ID})
			if err != nil {
				return nil, fmt.Errorf("failed to delete IGW: %w", err)
			}
		}
		return &pb.ApplyResponse{}, nil
	}

	var desired InternetGatewayConfig
	if err := decodeDesired(req.DesiredConfigJson, &desired); err != nil {
		return nil, fmt.Errorf("failed to unmarshal desired: %w", err)
	}

	// Create
	resp, err := p.ec2Client.CreateInternetGateway(ctx, &ec2.CreateInternetGatewayInput{})
	if err != nil {
		return nil, fmt.Errorf("failed to create IGW: %w", err)
	}
	igwID := *resp.InternetGateway.InternetGatewayId

	// Attach
	if desired.VpcID != "" {
		_, err := p.ec2Client.AttachInternetGateway(ctx, &ec2.AttachInternetGatewayInput{
			InternetGatewayId: &igwID,
			VpcId:             &desired.VpcID,
		})
		if err != nil {
			return nil, fmt.Errorf("failed to attach IGW: %w", err)
		}
	}

	// Tags
	if len(desired.Tags) > 0 {
		var tags []types.Tag
		for k, v := range desired.Tags {
			tags = append(tags, types.Tag{Key: &k, Value: &v})
		}
		_, _ = p.ec2Client.CreateTags(ctx, &ec2.CreateTagsInput{Resources: []string{igwID}, Tags: tags})
	}

	newState := InternetGatewayState{ID: igwID, VpcID: desired.VpcID}
	stateJSON, _ := json.Marshal(newState)
	return &pb.ApplyResponse{NewStateJson: stateJSON}, nil
}

// ElasticIP
type ElasticIPConfig struct {
	InstanceID         string            `json:"instance_id"`
	NetworkInterfaceID string            `json:"network_interface_id"`
	Tags               map[string]string `json:"tags"`
}

type ElasticIPState struct {
	AllocationID string `json:"allocationId"`
	PublicIP     string `json:"publicIp"`
	// InstanceID and NetworkInterfaceID record the applied (resolved)
	// association, so refresh can check it for drift when the configuration
	// references it.
	InstanceID         string `json:"instanceId,omitempty"`
	NetworkInterfaceID string `json:"networkInterfaceId,omitempty"`
}

func (p *Provider) applyElasticIP(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	if req.DesiredConfigJson == nil {
		var prior ElasticIPState
		if err := json.Unmarshal(req.PriorStateJson, &prior); err == nil && prior.AllocationID != "" {
			// An associated address can't be released.
			if err := p.associateAddress(ctx, prior.AllocationID, ElasticIPConfig{}); err != nil {
				return nil, err
			}
			_, err := p.ec2Client.ReleaseAddress(ctx, &ec2.ReleaseAddressInput{AllocationId: &prior.AllocationID})
			if err != nil {
				return nil, fmt.Errorf("failed to release EIP: %w", err)
			}
		}
		return &pb.ApplyResponse{}, nil
	}

	var desired ElasticIPConfig
	if err := decodeDesired(req.DesiredConfigJson, &desired); err != nil {
		return nil, fmt.Errorf("failed to unmarshal desired: %w", err)
	}

	// Check if already allocated (from Prior)
	if req.PriorStateJson != nil {
		// Just tagging? Or NoOp. For simplicity, assume immutable allocation.
		return &pb.ApplyResponse{NewStateJson: req.PriorStateJson}, nil
	}

	input := &ec2.AllocateAddressInput{Domain: types.DomainTypeVpc}
	if len(desired.Tags) > 0 {
		var tags []types.Tag
		for k, v := range desired.Tags {
			tags = append(tags, types.Tag{Key: aws.String(k), Value: aws.String(v)})
		}
		input.TagSpecifications = []types.TagSpecification{{ResourceType: types.ResourceTypeElasticIp, Tags: tags}}
	}
	resp, err := p.ec2Client.AllocateAddress(ctx, input)
	if err != nil {
		return nil, fmt.Errorf("failed to allocate address: %w", err)
	}
	if err := p.associateAddress(ctx, *resp.AllocationId, desired); err != nil {
		return nil, err
	}

	newState := ElasticIPState{AllocationID: *resp.AllocationId, PublicIP: *resp.PublicIp,
		InstanceID: desired.InstanceID, NetworkInterfaceID: desired.NetworkInterfaceID}
	stateJSON, _ := json.Marshal(newState)
	return &pb.ApplyResponse{NewStateJson: stateJSON}, nil
}

// NatGateway
type NatGatewayConfig struct {
	SubnetID     string            `json:"subnet_id"`
	AllocationID string            `json:"allocation_id"`
	Tags         map[string]string `json:"tags"`
}

type NatGatewayState struct {
	ID string `json:"id"`
}

func (p *Provider) applyNatGateway(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	if req.DesiredConfigJson == nil {
		var prior NatGatewayState
		if err := json.Unmarshal(req.PriorStateJson, &prior); err == nil && prior.ID != "" {
			_, err := p.ec2Client.DeleteNatGateway(ctx, &ec2.DeleteNatGatewayInput{NatGatewayId: &prior.ID})
			if err != nil {
				return nil, fmt.Errorf("failed to delete NAT GW: %w", err)
			}
		}
		return &pb.ApplyResponse{}, nil
	}

	var desired NatGatewayConfig
	if err := decodeDesired(req.DesiredConfigJson, &desired); err != nil {
		return nil, fmt.Errorf("failed to unmarshal desired: %w", err)
	}

	resp, err := p.ec2Client.CreateNatGateway(ctx, &ec2.CreateNatGatewayInput{
		SubnetId:     &desired.SubnetID,
		AllocationId: &desired.AllocationID,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to create NAT GW: %w", err)
	}

	// WAITER REQUIRED for NAT Gateway to be available? Usually not strictly for creation ID return,
	// but for Routes to reference it, it should exist.
	// We'll return ID immediately.

	newState := NatGatewayState{ID: *resp.NatGateway.NatGatewayId}
	stateJSON, _ := json.Marshal(newState)
	return &pb.ApplyResponse{NewStateJson: stateJSON}, nil
}

// RouteTable
type RouteConfig struct {
	DestinationCidrBlock string  `json:"destinationCidrBlock"`
	GatewayID            *string `json:"gatewayId"`
	NatGatewayID         *string `json:"natGatewayId"`
}

type RouteTableConfig struct {
	VpcID  string            `json:"vpc_id"`
	Routes []RouteConfig     `json:"routes"`
	Tags   map[string]string `json:"tags"`
}

type RouteTableState struct {
	ID string `json:"id"`
	// Routes are the routes last applied, with references resolved, so
	// refresh can check routes whose configuration holds references.
	Routes []RouteConfig `json:"routes,omitempty"`
}

func (p *Provider) applyRouteTable(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	if req.DesiredConfigJson == nil {
		var prior RouteTableState
		if err := json.Unmarshal(req.PriorStateJson, &prior); err == nil && prior.ID != "" {
			_, err := p.ec2Client.DeleteRouteTable(ctx, &ec2.DeleteRouteTableInput{RouteTableId: &prior.ID})
			if err != nil {
				return nil, fmt.Errorf("failed to delete RT: %w", err)
			}
		}
		return &pb.ApplyResponse{}, nil
	}

	var desired RouteTableConfig
	if err := decodeDesired(req.DesiredConfigJson, &desired); err != nil {
		return nil, fmt.Errorf("failed to unmarshal desired: %w", err)
	}

	// Create
	resp, err := p.ec2Client.CreateRouteTable(ctx, &ec2.CreateRouteTableInput{VpcId: &desired.VpcID})
	if err != nil {
		return nil, fmt.Errorf("failed to create RT: %w", err)
	}
	rtID := *resp.RouteTable.RouteTableId

	for _, route := range desired.Routes {
		if _, err := p.ec2Client.CreateRoute(ctx, route.createInput(rtID)); err != nil {
			return nil, fmt.Errorf("failed to create route to %s: %w", route.DestinationCidrBlock, err)
		}
	}

	newState := RouteTableState{ID: rtID, Routes: desired.Routes}
	stateJSON, _ := json.Marshal(newState)
	return &pb.ApplyResponse{NewStateJson: stateJSON}, nil
}
