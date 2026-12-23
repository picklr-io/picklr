package aws

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

// gatewayVpcDrift compares the VPC a gateway is attached to with the
// recorded one: the configured VPC, or the applied one in state (under
// stateKey) when the configuration references it. It returns the drifted
// inputs, or none.
func gatewayVpcDrift(live string, state, inputs map[string]any, stateKey string) map[string]any {
	recorded, _ := inputs["vpc_id"].(string)
	want := recorded
	if hasReference(recorded) {
		want = stateAttrs(state).get(stateKey)
	}
	if live == want {
		return map[string]any{}
	}
	if live == "" {
		return map[string]any{"vpc_id": nil}
	}
	return map[string]any{"vpc_id": live}
}

// internetGatewayVpcs returns the VPCs an internet gateway is attached to;
// ok is false when the gateway is gone.
func (p *Provider) internetGatewayVpcs(ctx context.Context, id string) (vpcs []string, ok bool, err error) {
	out, err := p.ec2Client.DescribeInternetGateways(ctx, &ec2.DescribeInternetGatewaysInput{InternetGatewayIds: []string{id}})
	if err != nil {
		if exists, ferr := found(err); !exists && ferr == nil {
			return nil, false, nil
		}
		return nil, false, err
	}
	if len(out.InternetGateways) == 0 {
		return nil, false, nil
	}
	for _, a := range out.InternetGateways[0].Attachments {
		vpcs = append(vpcs, aws.ToString(a.VpcId))
	}
	return vpcs, true, nil
}

// updateInternetGateway moves an internet gateway to its new VPC: it is
// detached from any other VPC and attached to the desired one (if any),
// keeping its ID so routes that use it can be pointed back at it. Tags
// change through the EC2 tag updater.
func (p *Provider) updateInternetGateway(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired InternetGatewayConfig
	var state InternetGatewayState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	vpcs, ok, err := p.internetGatewayVpcs(ctx, state.ID)
	if err != nil {
		return nil, fmt.Errorf("failed to read internet gateway: %w", err)
	}
	if !ok {
		return nil, fmt.Errorf("internet gateway %s not found", state.ID)
	}
	attached := false
	for _, v := range vpcs {
		if v == desired.VpcID {
			attached = true
			continue
		}
		if _, err := p.ec2Client.DetachInternetGateway(ctx, &ec2.DetachInternetGatewayInput{InternetGatewayId: aws.String(state.ID), VpcId: aws.String(v)}); err != nil {
			return nil, fmt.Errorf("failed to detach internet gateway from %s: %w", v, err)
		}
	}
	if desired.VpcID != "" && !attached {
		if _, err := p.ec2Client.AttachInternetGateway(ctx, &ec2.AttachInternetGatewayInput{InternetGatewayId: aws.String(state.ID), VpcId: aws.String(desired.VpcID)}); err != nil {
			return nil, fmt.Errorf("failed to attach internet gateway: %w", err)
		}
	}
	state.VpcID = desired.VpcID
	stateJSON, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	return &pb.ApplyResponse{NewStateJson: stateJSON}, nil
}

// readInternetGatewayInputs reads the VPC an internet gateway is attached
// to. A gateway attached to no VPC, or to one other than the recorded VPC,
// has drifted.
func readInternetGatewayInputs(p *Provider, ctx context.Context, id string, state, inputs map[string]any) (map[string]any, error) {
	vpcs, ok, err := p.internetGatewayVpcs(ctx, id)
	if err != nil || !ok {
		return nil, err
	}
	live := ""
	if len(vpcs) > 0 {
		live = vpcs[0]
	}
	return gatewayVpcDrift(live, state, inputs, "vpcId"), nil
}
