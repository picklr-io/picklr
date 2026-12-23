package aws

import (
	"context"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/iam"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

// peeringOptionChange returns the option to send for one side of a peering
// connection: nil when the desired value is unset or matches prior.
func peeringOptionChange(prior, desired *bool) *types.PeeringConnectionOptionsRequest {
	if desired == nil || (prior != nil && *prior == *desired) {
		return nil
	}
	return &types.PeeringConnectionOptionsRequest{AllowDnsResolutionFromRemoteVpc: aws.Bool(*desired)}
}

// setPeeringOptions sends the DNS resolution options that differ from prior
// (nil on create) with ModifyVpcPeeringConnectionOptions. The connection must
// be active.
func (p *Provider) setPeeringOptions(ctx context.Context, id string, prior *VpcPeeringConnectionConfig, desired *VpcPeeringConnectionConfig) error {
	var priorReq, priorAcc *bool
	if prior != nil {
		priorReq, priorAcc = prior.RequesterDNS, prior.AccepterDNS
	}
	input := &ec2.ModifyVpcPeeringConnectionOptionsInput{
		VpcPeeringConnectionId:            aws.String(id),
		RequesterPeeringConnectionOptions: peeringOptionChange(priorReq, desired.RequesterDNS),
		AccepterPeeringConnectionOptions:  peeringOptionChange(priorAcc, desired.AccepterDNS),
	}
	if input.RequesterPeeringConnectionOptions == nil && input.AccepterPeeringConnectionOptions == nil {
		return nil
	}
	if _, err := p.ec2Client.ModifyVpcPeeringConnectionOptions(ctx, input); err != nil {
		return fmt.Errorf("failed to modify peering connection options: %w", err)
	}
	return nil
}

// updateVpcPeeringConnection changes a peering connection's DNS resolution
// options in place. Tags change through the EC2 tag updater.
func (p *Provider) updateVpcPeeringConnection(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired VpcPeeringConnectionConfig
	var state VpcPeeringConnectionState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	if err := p.setPeeringOptions(ctx, state.ID, &prior, &desired); err != nil {
		return nil, err
	}
	return unchanged(req)
}

// readVpcPeeringConnectionInputs reads the DNS resolution options the
// configuration sets.
func readVpcPeeringConnectionInputs(p *Provider, ctx context.Context, id string, _, inputs map[string]any) (map[string]any, error) {
	out, err := p.ec2Client.DescribeVpcPeeringConnections(ctx, &ec2.DescribeVpcPeeringConnectionsInput{VpcPeeringConnectionIds: []string{id}})
	if err != nil {
		if ok, ferr := found(err); !ok && ferr == nil {
			return nil, nil
		}
		return nil, err
	}
	if len(out.VpcPeeringConnections) == 0 {
		return nil, nil
	}
	pc := out.VpcPeeringConnections[0]
	live := map[string]any{}
	side := func(key string, info *types.VpcPeeringConnectionVpcInfo) {
		if inputs[key] == nil || info == nil || info.PeeringOptions == nil {
			return
		}
		live[key] = aws.ToBool(info.PeeringOptions.AllowDnsResolutionFromRemoteVpc)
	}
	side("requester_allow_remote_vpc_dns_resolution", pc.RequesterVpcInfo)
	side("accepter_allow_remote_vpc_dns_resolution", pc.AccepterVpcInfo)
	return live, nil
}

// iamPath returns the path IAM uses for an unset one.
func iamPath(path string) string {
	if path == "" {
		return "/"
	}
	return path
}

// updateUser moves an IAM user to a new path with UpdateUser, keeping its
// keys, groups and policies. Tags change through its tagger.
func (p *Provider) updateUser(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired UserConfig
	var state UserState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	if iamPath(prior.Path) != iamPath(desired.Path) {
		_, err := p.iamClient.UpdateUser(ctx, &iam.UpdateUserInput{UserName: aws.String(state.Name), NewPath: aws.String(iamPath(desired.Path))})
		if err != nil {
			return nil, fmt.Errorf("failed to update user: %w", err)
		}
	}
	return unchanged(req)
}

// readUserInputs reads an IAM user's path.
func readUserInputs(p *Provider, ctx context.Context, name string, _, inputs map[string]any) (map[string]any, error) {
	out, err := p.iamClient.GetUser(ctx, &iam.GetUserInput{UserName: aws.String(name)})
	if err != nil {
		if ok, ferr := found(err); !ok && ferr == nil {
			return nil, nil
		}
		return nil, err
	}
	if out.User == nil {
		return nil, nil
	}
	live := map[string]any{}
	path := aws.ToString(out.User.Path)
	if recorded, _ := inputs["path"].(string); iamPath(recorded) != path {
		live["path"] = path
	}
	return live, nil
}
