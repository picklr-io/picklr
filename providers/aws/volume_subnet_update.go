package aws

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

// volumeShrinks forces a replacement when the desired size is smaller than
// the applied one: EBS volumes can only grow in place.
func volumeShrinks(prior, desired []byte) []string {
	var a, b VolumeConfig
	if json.Unmarshal(prior, &a) != nil || json.Unmarshal(desired, &b) != nil {
		return nil
	}
	if b.Size < a.Size {
		return []string{"size"}
	}
	return nil
}

// updateVolume grows a volume or changes its type with ModifyVolume. The
// volume stays attached and usable while AWS optimizes it, but AWS allows
// one modification per volume every six hours. Tags change through the EC2
// tag updater (see withTags).
func (p *Provider) updateVolume(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired VolumeConfig
	var state VolumeState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	input := &ec2.ModifyVolumeInput{VolumeId: &state.ID}
	if prior.Size != desired.Size {
		input.Size = aws.Int32(int32(desired.Size))
	}
	if prior.VolumeType != desired.VolumeType {
		input.VolumeType = ec2types.VolumeType(desired.VolumeType)
	}
	if input.Size == nil && input.VolumeType == "" {
		return unchanged(req)
	}
	if _, err := p.ec2Client.ModifyVolume(ctx, input); err != nil {
		return nil, fmt.Errorf("failed to modify volume: %w", err)
	}
	return unchanged(req)
}

// readVolumeInputs reads a volume's live size and type.
func readVolumeInputs(p *Provider, ctx context.Context, id string, _, _ map[string]any) (map[string]any, error) {
	out, err := p.ec2Client.DescribeVolumes(ctx, &ec2.DescribeVolumesInput{VolumeIds: []string{id}})
	if err != nil {
		if ok, ferr := found(err); !ok && ferr == nil {
			return nil, nil
		}
		return nil, err
	}
	if len(out.Volumes) == 0 {
		return nil, nil
	}
	v := out.Volumes[0]
	return map[string]any{
		"size":        aws.ToInt32(v.Size),
		"volume_type": string(v.VolumeType),
	}, nil
}

// updateSubnet changes whether instances launched in the subnet get a
// public IP address.
func (p *Provider) updateSubnet(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired SubnetConfig
	var state SubnetState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	if prior.MapPublicIpOnLaunch == desired.MapPublicIpOnLaunch {
		return unchanged(req)
	}
	_, err := p.ec2Client.ModifySubnetAttribute(ctx, &ec2.ModifySubnetAttributeInput{
		SubnetId:            &state.ID,
		MapPublicIpOnLaunch: &ec2types.AttributeBooleanValue{Value: aws.Bool(desired.MapPublicIpOnLaunch)},
	})
	if err != nil {
		return nil, fmt.Errorf("failed to set subnet public IP mapping: %w", err)
	}
	return unchanged(req)
}

// readSubnetInputs reads a subnet's live public IP mapping.
func readSubnetInputs(p *Provider, ctx context.Context, id string, _, _ map[string]any) (map[string]any, error) {
	out, err := p.ec2Client.DescribeSubnets(ctx, &ec2.DescribeSubnetsInput{SubnetIds: []string{id}})
	if err != nil {
		if ok, ferr := found(err); !ok && ferr == nil {
			return nil, nil
		}
		return nil, err
	}
	if len(out.Subnets) == 0 {
		return nil, nil
	}
	return map[string]any{"map_public_ip_on_launch": aws.ToBool(out.Subnets[0].MapPublicIpOnLaunch)}, nil
}
