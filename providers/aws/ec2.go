package aws

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/smithy-go"
	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

type InstanceConfig struct {
	AMI          string            `json:"ami"`
	InstanceType string            `json:"instance_type"`
	Tags         map[string]string `json:"tags"`
}

type InstanceState struct {
	ID        string `json:"id"`
	PublicIP  string `json:"public_ip"`
	PrivateIP string `json:"private_ip"`
}

func (p *Provider) planInstance(ctx context.Context, req *pb.PlanRequest) (*pb.PlanResponse, error) {

	if req.DesiredConfigJson == nil && req.PriorStateJson != nil {
		return &pb.PlanResponse{Action: pb.PlanResponse_DELETE}, nil
	}

	if req.PriorStateJson == nil {
		return &pb.PlanResponse{Action: pb.PlanResponse_CREATE}, nil
	}

	var prior InstanceState
	if err := json.Unmarshal(req.PriorStateJson, &prior); err != nil {
		return nil, fmt.Errorf("failed to unmarshal prior state: %w", err)
	}

	// 1. Check Drift
	resp, err := p.ec2Client.DescribeInstances(ctx, &ec2.DescribeInstancesInput{
		InstanceIds: []string{prior.ID},
	})
	if err != nil {
		// Check for InvalidInstanceID.NotFound
		var ae smithy.APIError
		if errors.As(err, &ae) {
			if ae.ErrorCode() == "InvalidInstanceID.NotFound" {
				return &pb.PlanResponse{Action: pb.PlanResponse_CREATE}, nil
			}
		}
		return nil, fmt.Errorf("failed to describe instance: %w", err)
	}

	if len(resp.Reservations) == 0 || len(resp.Reservations[0].Instances) == 0 {
		return &pb.PlanResponse{Action: pb.PlanResponse_CREATE}, nil
	}

	instance := resp.Reservations[0].Instances[0]

	if instance.State.Name == types.InstanceStateNameTerminated {
		return &pb.PlanResponse{Action: pb.PlanResponse_CREATE}, nil
	}

	// The instance exists: tags change in place, anything else replaces it.
	return planByAttributes(req)
}

func (p *Provider) applyInstance(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	// DELETE
	if req.DesiredConfigJson == nil {
		var prior InstanceState
		if err := json.Unmarshal(req.PriorStateJson, &prior); err != nil {
			return nil, fmt.Errorf("failed to unmarshal prior state: %w", err)
		}
		if prior.ID != "" {
			_, err := p.ec2Client.TerminateInstances(ctx, &ec2.TerminateInstancesInput{
				InstanceIds: []string{prior.ID},
			})
			if err != nil {
				return nil, fmt.Errorf("failed to terminate instance: %w", err)
			}
		}
		return &pb.ApplyResponse{}, nil
	}

	var desired InstanceConfig
	if err := decodeDesired(req.DesiredConfigJson, &desired); err != nil {
		return nil, fmt.Errorf("failed to unmarshal desired config: %w", err)
	}

	// CREATE
	runInput := &ec2.RunInstancesInput{
		ImageId:      &desired.AMI,
		InstanceType: types.InstanceType(desired.InstanceType),
		MinCount:     func(i int32) *int32 { return &i }(1),
		MaxCount:     func(i int32) *int32 { return &i }(1),
	}

	resp, err := p.ec2Client.RunInstances(ctx, runInput)
	if err != nil {
		return nil, fmt.Errorf("failed to run instance: %w", err)
	}

	if len(resp.Instances) == 0 {
		return nil, fmt.Errorf("no instances created")
	}

	instance := resp.Instances[0]

	// Wait for running state
	waiter := ec2.NewInstanceRunningWaiter(p.ec2Client)
	if err := waiter.Wait(ctx, &ec2.DescribeInstancesInput{
		InstanceIds: []string{*instance.InstanceId},
	}, 5*time.Minute); err != nil {
		return nil, fmt.Errorf("failed to wait for instance running: %w", err)
	}

	// Tags
	if len(desired.Tags) > 0 {
		var tags []types.Tag
		for k, v := range desired.Tags {
			tags = append(tags, types.Tag{Key: &k, Value: &v})
		}
		_, err := p.ec2Client.CreateTags(ctx, &ec2.CreateTagsInput{
			Resources: []string{*instance.InstanceId},
			Tags:      tags,
		})
		if err != nil {
			// Log warning but don't fail? Or fail.
		}
	}

	newState := InstanceState{
		ID: *instance.InstanceId,
		// IPs might not be available immediately.
	}
	stateJSON, _ := json.Marshal(newState)

	return &pb.ApplyResponse{NewStateJson: stateJSON}, nil
}

// KeyPair
type KeyPairConfig struct {
	Name      string `json:"key_name"`
	PublicKey string `json:"public_key"`
}

type KeyPairState struct {
	KeyName   string `json:"keyName"`
	KeyPairID string `json:"keyPairId"`
}

func (p *Provider) applyKeyPair(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	if req.DesiredConfigJson == nil {
		var prior KeyPairState
		if err := json.Unmarshal(req.PriorStateJson, &prior); err == nil && prior.KeyName != "" {
			_, err := p.ec2Client.DeleteKeyPair(ctx, &ec2.DeleteKeyPairInput{KeyName: &prior.KeyName})
			if err != nil {
				return nil, fmt.Errorf("failed to delete key pair: %w", err)
			}
		}
		return &pb.ApplyResponse{}, nil
	}

	var desired KeyPairConfig
	if err := decodeDesired(req.DesiredConfigJson, &desired); err != nil {
		return nil, fmt.Errorf("failed to unmarshal desired: %w", err)
	}

	// Import or Create
	var keyName string
	var keyPairID string

	if desired.PublicKey != "" {
		resp, err := p.ec2Client.ImportKeyPair(ctx, &ec2.ImportKeyPairInput{
			KeyName:           &desired.Name,
			PublicKeyMaterial: []byte(desired.PublicKey),
		})
		if err != nil {
			return nil, fmt.Errorf("failed to import key pair: %w", err)
		}
		keyName = *resp.KeyName
		keyPairID = *resp.KeyPairId
	} else {
		resp, err := p.ec2Client.CreateKeyPair(ctx, &ec2.CreateKeyPairInput{
			KeyName: &desired.Name,
		})
		if err != nil {
			return nil, fmt.Errorf("failed to create key pair: %w", err)
		}
		keyName = *resp.KeyName
		keyPairID = *resp.KeyPairId
	}

	newState := KeyPairState{KeyName: keyName, KeyPairID: keyPairID}
	stateJSON, _ := json.Marshal(newState)
	return &pb.ApplyResponse{NewStateJson: stateJSON}, nil
}

// LaunchTemplate
type BlockDeviceMapping struct {
	DeviceName string `json:"deviceName"`
	EBS        struct {
		VolumeSize          int    `json:"volumeSize"`
		VolumeType          string `json:"volumeType"`
		DeleteOnTermination bool   `json:"deleteOnTermination"`
	} `json:"ebs"`
}

type LaunchTemplateConfig struct {
	Name               string               `json:"launch_template_name"`
	ImageID            string               `json:"image_id"`
	InstanceType       string               `json:"instance_type"`
	KeyName            string               `json:"key_name"`
	UserData           string               `json:"user_data"`
	IAMInstanceProfile map[string]string    `json:"iam_instance_profile"`
	SecurityGroupIDs   []string             `json:"security_group_ids"`
	BlockDevices       []BlockDeviceMapping `json:"block_device_mappings"`
}

type LaunchTemplateState struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Version is the default version Picklr made last.
	Version int64 `json:"version,omitempty"`
}

func (p *Provider) applyLaunchTemplate(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	if req.DesiredConfigJson == nil {
		var prior LaunchTemplateState
		if err := json.Unmarshal(req.PriorStateJson, &prior); err == nil && prior.ID != "" {
			_, err := p.ec2Client.DeleteLaunchTemplate(ctx, &ec2.DeleteLaunchTemplateInput{LaunchTemplateId: &prior.ID})
			if err != nil {
				return nil, fmt.Errorf("failed to delete launch template: %w", err)
			}
		}
		return &pb.ApplyResponse{}, nil
	}

	var desired LaunchTemplateConfig
	if err := decodeDesired(req.DesiredConfigJson, &desired); err != nil {
		return nil, fmt.Errorf("failed to unmarshal desired: %w", err)
	}

	input := &ec2.CreateLaunchTemplateInput{
		LaunchTemplateName: &desired.Name,
		LaunchTemplateData: desired.data(),
	}

	resp, err := p.ec2Client.CreateLaunchTemplate(ctx, input)
	if err != nil {
		return nil, fmt.Errorf("failed to create launch template: %w", err)
	}

	newState := LaunchTemplateState{ID: *resp.LaunchTemplate.LaunchTemplateId, Name: *resp.LaunchTemplate.LaunchTemplateName,
		Version: aws.ToInt64(resp.LaunchTemplate.LatestVersionNumber)}
	stateJSON, _ := json.Marshal(newState)
	return &pb.ApplyResponse{NewStateJson: stateJSON}, nil
}

// Volume
type VolumeConfig struct {
	AvailabilityZone string            `json:"availability_zone"`
	Size             int               `json:"size"`
	VolumeType       string            `json:"volume_type"`
	Tags             map[string]string `json:"tags"`
}

type VolumeState struct {
	ID string `json:"id"`
}

func (p *Provider) applyVolume(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	if req.DesiredConfigJson == nil {
		var prior VolumeState
		if err := json.Unmarshal(req.PriorStateJson, &prior); err == nil && prior.ID != "" {
			_, err := p.ec2Client.DeleteVolume(ctx, &ec2.DeleteVolumeInput{VolumeId: &prior.ID})
			if err != nil {
				return nil, fmt.Errorf("failed to delete volume: %w", err)
			}
		}
		return &pb.ApplyResponse{}, nil
	}

	var desired VolumeConfig
	if err := decodeDesired(req.DesiredConfigJson, &desired); err != nil {
		return nil, fmt.Errorf("failed to unmarshal desired: %w", err)
	}

	input := &ec2.CreateVolumeInput{
		AvailabilityZone: &desired.AvailabilityZone,
		Size:             func(i int32) *int32 { return &i }(int32(desired.Size)),
		VolumeType:       types.VolumeType(desired.VolumeType),
	}

	if len(desired.Tags) > 0 {
		var tags []types.Tag
		for k, v := range desired.Tags {
			tags = append(tags, types.Tag{Key: &k, Value: &v})
		}
		input.TagSpecifications = []types.TagSpecification{
			{ResourceType: types.ResourceTypeVolume, Tags: tags},
		}
	}

	resp, err := p.ec2Client.CreateVolume(ctx, input)
	if err != nil {
		return nil, fmt.Errorf("failed to create volume: %w", err)
	}

	newState := VolumeState{ID: *resp.VolumeId}
	stateJSON, _ := json.Marshal(newState)
	return &pb.ApplyResponse{NewStateJson: stateJSON}, nil
}

// NetworkAcl
type NetworkAclEntry struct {
	RuleNumber int    `json:"ruleNumber"`
	Protocol   string `json:"protocol"`
	RuleAction string `json:"ruleAction"`
	CidrBlock  string `json:"cidrBlock"`
	FromPort   int    `json:"fromPort"`
	ToPort     int    `json:"toPort"`
}

type NetworkAclConfig struct {
	VpcID   string            `json:"vpc_id"`
	Ingress []NetworkAclEntry `json:"ingress"`
	Egress  []NetworkAclEntry `json:"egress"`
	Tags    map[string]string `json:"tags"`
}

type NetworkAclState struct {
	ID string `json:"id"`
}

func (p *Provider) applyNetworkAcl(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	if req.DesiredConfigJson == nil {
		var prior NetworkAclState
		if err := json.Unmarshal(req.PriorStateJson, &prior); err == nil && prior.ID != "" {
			_, err := p.ec2Client.DeleteNetworkAcl(ctx, &ec2.DeleteNetworkAclInput{NetworkAclId: &prior.ID})
			if err != nil {
				return nil, fmt.Errorf("failed to delete network acl: %w", err)
			}
		}
		return &pb.ApplyResponse{}, nil
	}

	var desired NetworkAclConfig
	if err := decodeDesired(req.DesiredConfigJson, &desired); err != nil {
		return nil, fmt.Errorf("failed to unmarshal desired: %w", err)
	}

	// Create ACL
	input := &ec2.CreateNetworkAclInput{
		VpcId: &desired.VpcID,
	}

	if len(desired.Tags) > 0 {
		var tags []types.Tag
		for k, v := range desired.Tags {
			tags = append(tags, types.Tag{Key: &k, Value: &v})
		}
		input.TagSpecifications = []types.TagSpecification{
			{ResourceType: types.ResourceTypeNetworkAcl, Tags: tags},
		}
	}

	resp, err := p.ec2Client.CreateNetworkAcl(ctx, input)
	if err != nil {
		return nil, fmt.Errorf("failed to create network acl: %w", err)
	}
	aclID := resp.NetworkAcl.NetworkAclId

	for _, entry := range desired.Ingress {
		if _, err := p.ec2Client.CreateNetworkAclEntry(ctx, entry.createInput(*aclID, false)); err != nil {
			return nil, fmt.Errorf("failed to create ingress entry %d: %w", entry.RuleNumber, err)
		}
	}
	for _, entry := range desired.Egress {
		if _, err := p.ec2Client.CreateNetworkAclEntry(ctx, entry.createInput(*aclID, true)); err != nil {
			return nil, fmt.Errorf("failed to create egress entry %d: %w", entry.RuleNumber, err)
		}
	}

	newState := NetworkAclState{ID: *aclID}
	stateJSON, _ := json.Marshal(newState)
	return &pb.ApplyResponse{NewStateJson: stateJSON}, nil
}

// VpcPeeringConnection
type VpcPeeringConnectionConfig struct {
	VpcID      string `json:"vpc_id"`
	PeerVpcID  string `json:"peer_vpc_id"`
	AutoAccept bool   `json:"auto_accept"`
	// RequesterDNS and AccepterDNS allow each side to resolve the other's
	// private DNS names; nil leaves the setting alone.
	RequesterDNS *bool             `json:"requester_allow_remote_vpc_dns_resolution"`
	AccepterDNS  *bool             `json:"accepter_allow_remote_vpc_dns_resolution"`
	Tags         map[string]string `json:"tags"`
}

type VpcPeeringConnectionState struct {
	ID string `json:"id"`
}

func (p *Provider) applyVpcPeeringConnection(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	if req.DesiredConfigJson == nil {
		var prior VpcPeeringConnectionState
		if err := json.Unmarshal(req.PriorStateJson, &prior); err == nil && prior.ID != "" {
			_, err := p.ec2Client.DeleteVpcPeeringConnection(ctx, &ec2.DeleteVpcPeeringConnectionInput{VpcPeeringConnectionId: &prior.ID})
			if err != nil {
				return nil, fmt.Errorf("failed to delete peering connection: %w", err)
			}
		}
		return &pb.ApplyResponse{}, nil
	}

	var desired VpcPeeringConnectionConfig
	if err := decodeDesired(req.DesiredConfigJson, &desired); err != nil {
		return nil, fmt.Errorf("failed to unmarshal desired: %w", err)
	}

	input := &ec2.CreateVpcPeeringConnectionInput{
		VpcId:     &desired.VpcID,
		PeerVpcId: &desired.PeerVpcID,
	}
	if len(desired.Tags) > 0 {
		var tags []types.Tag
		for k, v := range desired.Tags {
			tags = append(tags, types.Tag{Key: &k, Value: &v})
		}
		input.TagSpecifications = []types.TagSpecification{
			{ResourceType: types.ResourceTypeVpcPeeringConnection, Tags: tags},
		}
	}

	resp, err := p.ec2Client.CreateVpcPeeringConnection(ctx, input)
	if err != nil {
		return nil, fmt.Errorf("failed to create peering connection: %w", err)
	}

	peeringID := resp.VpcPeeringConnection.VpcPeeringConnectionId

	if desired.AutoAccept {
		_, err := p.ec2Client.AcceptVpcPeeringConnection(ctx, &ec2.AcceptVpcPeeringConnectionInput{
			VpcPeeringConnectionId: peeringID,
		})
		if err != nil {
			return nil, fmt.Errorf("failed to accept peering connection: %w", err)
		}
		if err := p.setPeeringOptions(ctx, *peeringID, nil, &desired); err != nil {
			return nil, err
		}
	}

	newState := VpcPeeringConnectionState{ID: *peeringID}
	stateJSON, _ := json.Marshal(newState)
	return &pb.ApplyResponse{NewStateJson: stateJSON}, nil
}

// TransitGateway
type TransitGatewayConfig struct {
	Description                  string            `json:"description"`
	DnsSupport                   *bool             `json:"dns_support"`
	VpnEcmpSupport               *bool             `json:"vpn_ecmp_support"`
	AutoAcceptSharedAttachments  *bool             `json:"auto_accept_shared_attachments"`
	DefaultRouteTableAssociation *bool             `json:"default_route_table_association"`
	DefaultRouteTablePropagation *bool             `json:"default_route_table_propagation"`
	Tags                         map[string]string `json:"tags"`
}

type TransitGatewayState struct {
	ID string `json:"id"`
}

func (p *Provider) applyTransitGateway(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	if req.DesiredConfigJson == nil {
		var prior TransitGatewayState
		if err := json.Unmarshal(req.PriorStateJson, &prior); err == nil && prior.ID != "" {
			_, err := p.ec2Client.DeleteTransitGateway(ctx, &ec2.DeleteTransitGatewayInput{TransitGatewayId: &prior.ID})
			if err != nil {
				return nil, fmt.Errorf("failed to delete transit gateway: %w", err)
			}
		}
		return &pb.ApplyResponse{}, nil
	}

	var desired TransitGatewayConfig
	if err := decodeDesired(req.DesiredConfigJson, &desired); err != nil {
		return nil, fmt.Errorf("failed to unmarshal desired: %w", err)
	}

	input := &ec2.CreateTransitGatewayInput{Options: desired.requestOptions(TransitGatewayConfig{})}
	if desired.Description != "" {
		input.Description = &desired.Description
	}
	if len(desired.Tags) > 0 {
		var tags []types.Tag
		for k, v := range desired.Tags {
			tags = append(tags, types.Tag{Key: &k, Value: &v})
		}
		input.TagSpecifications = []types.TagSpecification{
			{ResourceType: types.ResourceTypeTransitGateway, Tags: tags},
		}
	}

	resp, err := p.ec2Client.CreateTransitGateway(ctx, input)
	if err != nil {
		return nil, fmt.Errorf("failed to create transit gateway: %w", err)
	}

	newState := TransitGatewayState{ID: *resp.TransitGateway.TransitGatewayId}
	stateJSON, _ := json.Marshal(newState)
	return &pb.ApplyResponse{NewStateJson: stateJSON}, nil
}

// TransitGatewayAttachment
type TransitGatewayAttachmentConfig struct {
	TransitGatewayID string            `json:"transit_gateway_id"`
	VpcID            string            `json:"vpc_id"`
	SubnetIDs        []string          `json:"subnet_ids"`
	DNSSupport       *bool             `json:"dns_support"`
	IPv6Support      *bool             `json:"ipv6_support"`
	ApplianceMode    *bool             `json:"appliance_mode_support"`
	Tags             map[string]string `json:"tags"`
}

type TransitGatewayAttachmentState struct {
	ID string `json:"id"`
	// SubnetIDs records the applied (resolved) subnets, so refresh can
	// check them for drift when the configuration references them.
	SubnetIDs []string `json:"subnet_ids,omitempty"`
}

func (p *Provider) applyTransitGatewayAttachment(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	if req.DesiredConfigJson == nil {
		var prior TransitGatewayAttachmentState
		if err := json.Unmarshal(req.PriorStateJson, &prior); err == nil && prior.ID != "" {
			_, err := p.ec2Client.DeleteTransitGatewayVpcAttachment(ctx, &ec2.DeleteTransitGatewayVpcAttachmentInput{TransitGatewayAttachmentId: &prior.ID})
			if err != nil {
				return nil, fmt.Errorf("failed to delete tgw attachment: %w", err)
			}
		}
		return &pb.ApplyResponse{}, nil
	}

	var desired TransitGatewayAttachmentConfig
	if err := decodeDesired(req.DesiredConfigJson, &desired); err != nil {
		return nil, fmt.Errorf("failed to unmarshal desired: %w", err)
	}

	input := &ec2.CreateTransitGatewayVpcAttachmentInput{
		TransitGatewayId: &desired.TransitGatewayID,
		VpcId:            &desired.VpcID,
		SubnetIds:        desired.SubnetIDs,
		Options:          desired.createOptions(),
	}
	if len(desired.Tags) > 0 {
		var tags []types.Tag
		for k, v := range desired.Tags {
			tags = append(tags, types.Tag{Key: &k, Value: &v})
		}
		input.TagSpecifications = []types.TagSpecification{
			{ResourceType: types.ResourceTypeTransitGatewayAttachment, Tags: tags},
		}
	}

	resp, err := p.ec2Client.CreateTransitGatewayVpcAttachment(ctx, input)
	if err != nil {
		return nil, fmt.Errorf("failed to create tgw attachment: %w", err)
	}

	newState := TransitGatewayAttachmentState{ID: *resp.TransitGatewayVpcAttachment.TransitGatewayAttachmentId, SubnetIDs: desired.SubnetIDs}
	stateJSON, _ := json.Marshal(newState)
	return &pb.ApplyResponse{NewStateJson: stateJSON}, nil
}

// VpcEndpoint
type VpcEndpointConfig struct {
	VpcID            string            `json:"vpc_id"`
	ServiceName      string            `json:"service_name"`
	VpcEndpointType  string            `json:"vpc_endpoint_type"`
	RouteTableIDs    []string          `json:"route_table_ids"`
	SubnetIDs        []string          `json:"subnet_ids"`
	SecurityGroupIDs []string          `json:"security_group_ids"`
	Policy           string            `json:"policy"`
	Tags             map[string]string `json:"tags"`
}

type VpcEndpointState struct {
	ID string `json:"id"`
}

func (p *Provider) applyVpcEndpoint(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	if req.DesiredConfigJson == nil {
		var prior VpcEndpointState
		if err := json.Unmarshal(req.PriorStateJson, &prior); err == nil && prior.ID != "" {
			_, err := p.ec2Client.DeleteVpcEndpoints(ctx, &ec2.DeleteVpcEndpointsInput{VpcEndpointIds: []string{prior.ID}})
			if err != nil {
				return nil, fmt.Errorf("failed to delete vpc endpoint: %w", err)
			}
		}
		return &pb.ApplyResponse{}, nil
	}

	var desired VpcEndpointConfig
	if err := decodeDesired(req.DesiredConfigJson, &desired); err != nil {
		return nil, fmt.Errorf("failed to unmarshal desired: %w", err)
	}

	input := &ec2.CreateVpcEndpointInput{
		VpcId:           &desired.VpcID,
		ServiceName:     &desired.ServiceName,
		VpcEndpointType: types.VpcEndpointType(desired.VpcEndpointType),
	}
	if len(desired.RouteTableIDs) > 0 {
		input.RouteTableIds = desired.RouteTableIDs
	}
	if len(desired.SubnetIDs) > 0 {
		input.SubnetIds = desired.SubnetIDs
	}
	if len(desired.SecurityGroupIDs) > 0 {
		input.SecurityGroupIds = desired.SecurityGroupIDs
	}
	input.PolicyDocument = optional(desired.Policy)

	if len(desired.Tags) > 0 {
		var tags []types.Tag
		for k, v := range desired.Tags {
			tags = append(tags, types.Tag{Key: &k, Value: &v})
		}
		input.TagSpecifications = []types.TagSpecification{
			{ResourceType: types.ResourceTypeVpcEndpoint, Tags: tags},
		}
	}

	resp, err := p.ec2Client.CreateVpcEndpoint(ctx, input)
	if err != nil {
		return nil, fmt.Errorf("failed to create vpc endpoint: %w", err)
	}

	newState := VpcEndpointState{ID: *resp.VpcEndpoint.VpcEndpointId}
	stateJSON, _ := json.Marshal(newState)
	return &pb.ApplyResponse{NewStateJson: stateJSON}, nil
}

// PlacementGroup
type PlacementGroupConfig struct {
	Name     string            `json:"name"`
	Strategy string            `json:"strategy"`
	Tags     map[string]string `json:"tags"`
}

type PlacementGroupState struct {
	Name string `json:"name"`
	ID   string `json:"id"`
}

func (p *Provider) applyPlacementGroup(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	if req.DesiredConfigJson == nil {
		var prior PlacementGroupState
		if err := json.Unmarshal(req.PriorStateJson, &prior); err == nil && prior.Name != "" {
			_, err := p.ec2Client.DeletePlacementGroup(ctx, &ec2.DeletePlacementGroupInput{GroupName: &prior.Name})
			if err != nil {
				return nil, fmt.Errorf("failed to delete placement group: %w", err)
			}
		}
		return &pb.ApplyResponse{}, nil
	}

	var desired PlacementGroupConfig
	if err := decodeDesired(req.DesiredConfigJson, &desired); err != nil {
		return nil, fmt.Errorf("failed to unmarshal desired: %w", err)
	}

	input := &ec2.CreatePlacementGroupInput{
		GroupName: &desired.Name,
		Strategy:  types.PlacementStrategy(desired.Strategy),
	}

	if len(desired.Tags) > 0 {
		var tags []types.Tag
		for k, v := range desired.Tags {
			tags = append(tags, types.Tag{Key: &k, Value: &v})
		}
		input.TagSpecifications = []types.TagSpecification{
			{ResourceType: types.ResourceTypePlacementGroup, Tags: tags},
		}
	}

	resp, err := p.ec2Client.CreatePlacementGroup(ctx, input)
	if err != nil {
		return nil, fmt.Errorf("failed to create placement group: %w", err)
	}

	newState := PlacementGroupState{
		Name: *resp.PlacementGroup.GroupName,
		ID:   *resp.PlacementGroup.GroupId,
	}
	stateJSON, _ := json.Marshal(newState)
	return &pb.ApplyResponse{NewStateJson: stateJSON}, nil
}
