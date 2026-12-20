package aws

import (
	"context"
	"fmt"
	"slices"
	"strconv"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

// data builds the launch template's settings.
func (c LaunchTemplateConfig) data() *types.RequestLaunchTemplateData {
	data := &types.RequestLaunchTemplateData{
		ImageId:      optional(c.ImageID),
		InstanceType: types.InstanceType(c.InstanceType),
		KeyName:      optional(c.KeyName),
		UserData:     optional(c.UserData),
	}
	if len(c.SecurityGroupIDs) > 0 {
		data.SecurityGroupIds = c.SecurityGroupIDs
	}
	if v := c.IAMInstanceProfile["arn"]; v != "" {
		data.IamInstanceProfile = &types.LaunchTemplateIamInstanceProfileSpecificationRequest{Arn: aws.String(v)}
	}
	for _, bd := range c.BlockDevices {
		data.BlockDeviceMappings = append(data.BlockDeviceMappings, types.LaunchTemplateBlockDeviceMappingRequest{
			DeviceName: aws.String(bd.DeviceName),
			Ebs: &types.LaunchTemplateEbsBlockDeviceRequest{
				VolumeSize:          aws.Int32(int32(bd.EBS.VolumeSize)),
				VolumeType:          types.VolumeType(bd.EBS.VolumeType),
				DeleteOnTermination: aws.Bool(bd.EBS.DeleteOnTermination),
			},
		})
	}
	return data
}

// updateLaunchTemplate saves the desired settings as a new version of the
// template and makes it the default, keeping the template's ID and name, so
// Auto Scaling groups and instances launched from the default version pick
// up the change. Earlier versions stay, as AWS keeps them for rollback.
func (p *Provider) updateLaunchTemplate(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired LaunchTemplateConfig
	var state LaunchTemplateState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	out, err := p.ec2Client.CreateLaunchTemplateVersion(ctx, &ec2.CreateLaunchTemplateVersionInput{
		LaunchTemplateId:   aws.String(state.ID),
		LaunchTemplateData: desired.data(),
	})
	if err != nil {
		return nil, fmt.Errorf("failed to create launch template version: %w", err)
	}
	version := aws.ToInt64(out.LaunchTemplateVersion.VersionNumber)
	if _, err := p.ec2Client.ModifyLaunchTemplate(ctx, &ec2.ModifyLaunchTemplateInput{
		LaunchTemplateId: aws.String(state.ID),
		DefaultVersion:   aws.String(strconv.FormatInt(version, 10)),
	}); err != nil {
		return nil, fmt.Errorf("failed to set the default launch template version: %w", err)
	}
	state.Version = version
	return marshalNewState(state)
}

// readLaunchTemplateInputs reads the default version's image, instance
// type, key, user data and security groups, so a different default version
// set outside Picklr reads as drift.
func readLaunchTemplateInputs(p *Provider, ctx context.Context, id string, _, inputs map[string]any) (map[string]any, error) {
	out, err := p.ec2Client.DescribeLaunchTemplateVersions(ctx, &ec2.DescribeLaunchTemplateVersionsInput{
		LaunchTemplateId: aws.String(id), Versions: []string{"$Default"}})
	if err != nil {
		if ok, ferr := found(err); !ok && ferr == nil {
			return nil, nil
		}
		return nil, err
	}
	if len(out.LaunchTemplateVersions) == 0 || out.LaunchTemplateVersions[0].LaunchTemplateData == nil {
		return nil, nil
	}
	d := out.LaunchTemplateVersions[0].LaunchTemplateData
	live := map[string]any{}
	for key, v := range map[string]string{
		"image_id":      aws.ToString(d.ImageId),
		"instance_type": string(d.InstanceType),
		"key_name":      aws.ToString(d.KeyName),
		"user_data":     aws.ToString(d.UserData),
	} {
		if !hasReference(inputs[key]) {
			live[key] = unlessDefault(v, "", inputs[key])
		}
	}
	if !hasReference(inputs["security_group_ids"]) {
		live["security_group_ids"] = liveList(d.SecurityGroupIds, inputs["security_group_ids"])
	}
	return live, nil
}

// updateVpcEndpoint changes an endpoint's policy, route tables, subnets and
// security groups with ModifyVpcEndpoint, adding and removing only what
// differs from the endpoint's live settings, so it keeps its ID and DNS
// names. A removed policy resets to AWS's full-access default. Tags change
// through the EC2 tag updater (see withTags).
func (p *Provider) updateVpcEndpoint(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired VpcEndpointConfig
	var state VpcEndpointState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	out, err := p.ec2Client.DescribeVpcEndpoints(ctx, &ec2.DescribeVpcEndpointsInput{VpcEndpointIds: []string{state.ID}})
	if err != nil {
		return nil, fmt.Errorf("failed to read VPC endpoint: %w", err)
	}
	if len(out.VpcEndpoints) == 0 {
		return nil, fmt.Errorf("VPC endpoint %s not found", state.ID)
	}
	ep := out.VpcEndpoints[0]
	var groups []string
	for _, g := range ep.Groups {
		groups = append(groups, aws.ToString(g.GroupId))
	}
	in := &ec2.ModifyVpcEndpointInput{VpcEndpointId: aws.String(state.ID)}
	in.AddRouteTableIds, in.RemoveRouteTableIds = setChanges(ep.RouteTableIds, desired.RouteTableIDs)
	in.AddSubnetIds, in.RemoveSubnetIds = setChanges(ep.SubnetIds, desired.SubnetIDs)
	in.AddSecurityGroupIds, in.RemoveSecurityGroupIds = setChanges(groups, desired.SecurityGroupIDs)
	if prior.Policy != desired.Policy {
		if desired.Policy == "" {
			in.ResetPolicy = aws.Bool(true)
		} else {
			in.PolicyDocument = aws.String(desired.Policy)
		}
	}
	if len(in.AddRouteTableIds)+len(in.RemoveRouteTableIds)+len(in.AddSubnetIds)+len(in.RemoveSubnetIds)+
		len(in.AddSecurityGroupIds)+len(in.RemoveSecurityGroupIds) == 0 && in.ResetPolicy == nil && in.PolicyDocument == nil {
		return unchanged(req)
	}
	if _, err := p.ec2Client.ModifyVpcEndpoint(ctx, in); err != nil {
		return nil, fmt.Errorf("failed to modify VPC endpoint: %w", err)
	}
	return unchanged(req)
}

// setChanges returns the items to add to live to get desired, and those to
// remove.
func setChanges(live, desired []string) (add, remove []string) {
	for _, d := range desired {
		if !slices.Contains(live, d) {
			add = append(add, d)
		}
	}
	for _, l := range live {
		if !slices.Contains(desired, l) {
			remove = append(remove, l)
		}
	}
	return add, remove
}

// readVpcEndpointInputs reads an endpoint's live policy (when configured)
// and its route tables, subnets and security groups (as sets, when not
// references).
func readVpcEndpointInputs(p *Provider, ctx context.Context, id string, _, inputs map[string]any) (map[string]any, error) {
	out, err := p.ec2Client.DescribeVpcEndpoints(ctx, &ec2.DescribeVpcEndpointsInput{VpcEndpointIds: []string{id}})
	if err != nil {
		if ok, ferr := found(err); !ok && ferr == nil {
			return nil, nil
		}
		return nil, err
	}
	if len(out.VpcEndpoints) == 0 {
		return nil, nil
	}
	ep := out.VpcEndpoints[0]
	live := map[string]any{}
	if recorded, ok := inputs["policy"].(string); ok && !hasReference(recorded) {
		policy := aws.ToString(ep.PolicyDocument)
		if sameJSON(policy, recorded) {
			policy = recorded
		}
		live["policy"] = policy
	}
	var groups []string
	for _, g := range ep.Groups {
		groups = append(groups, aws.ToString(g.GroupId))
	}
	for key, v := range map[string][]string{
		"route_table_ids":    ep.RouteTableIds,
		"subnet_ids":         ep.SubnetIds,
		"security_group_ids": groups,
	} {
		if !hasReference(inputs[key]) {
			live[key] = liveList(v, inputs[key])
		}
	}
	return live, nil
}
