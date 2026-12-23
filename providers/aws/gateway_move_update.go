package aws

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"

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

// vpnGatewayVpcs returns the VPCs a VPN gateway is attached (or
// attaching) to; ok is false when the gateway is gone.
func (p *Provider) vpnGatewayVpcs(ctx context.Context, id string) (vpcs []string, ok bool, err error) {
	out, err := p.ec2Client.DescribeVpnGateways(ctx, &ec2.DescribeVpnGatewaysInput{VpnGatewayIds: []string{id}})
	if err != nil {
		if exists, ferr := found(err); !exists && ferr == nil {
			return nil, false, nil
		}
		return nil, false, err
	}
	if len(out.VpnGateways) == 0 || out.VpnGateways[0].State == ec2types.VpnStateDeleted {
		return nil, false, nil
	}
	for _, a := range out.VpnGateways[0].VpcAttachments {
		if a.State == ec2types.AttachmentStatusAttached || a.State == ec2types.AttachmentStatusAttaching {
			vpcs = append(vpcs, aws.ToString(a.VpcId))
		}
	}
	return vpcs, true, nil
}

// moveVpnGateway detaches a VPN gateway from every VPC but vpc and attaches
// it to vpc (none when empty).
func (p *Provider) moveVpnGateway(ctx context.Context, id, vpc string) error {
	vpcs, ok, err := p.vpnGatewayVpcs(ctx, id)
	if err != nil {
		return fmt.Errorf("failed to read VPN gateway: %w", err)
	}
	if !ok {
		return nil
	}
	attached, detached := false, false
	for _, v := range vpcs {
		if v == vpc {
			attached = true
			continue
		}
		detached = true
		if _, err := p.ec2Client.DetachVpnGateway(ctx, &ec2.DetachVpnGatewayInput{VpnGatewayId: aws.String(id), VpcId: aws.String(v)}); err != nil {
			return fmt.Errorf("failed to detach VPN gateway from %s: %w", v, err)
		}
	}
	if detached {
		if err := p.waitVpnGatewayDetached(ctx, id, vpc); err != nil {
			return err
		}
	}
	if vpc != "" && !attached {
		if _, err := p.ec2Client.AttachVpnGateway(ctx, &ec2.AttachVpnGatewayInput{VpnGatewayId: aws.String(id), VpcId: aws.String(vpc)}); err != nil {
			return fmt.Errorf("failed to attach VPN gateway: %w", err)
		}
	}
	return nil
}

// updateVpnGateway moves a VPN gateway to its new VPC, keeping its ID and
// the VPN connections that use it. Tags change through the EC2 tag updater.
func (p *Provider) updateVpnGateway(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired VpnGatewayConfig
	var state VpnGatewayState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	if err := p.moveVpnGateway(ctx, state.VpnGatewayId, desired.VpcId); err != nil {
		return nil, err
	}
	state.VpcId = desired.VpcId
	stateJSON, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	return &pb.ApplyResponse{NewStateJson: stateJSON}, nil
}

// readVpnGatewayInputs reads the VPC a VPN gateway is attached to.
func readVpnGatewayInputs(p *Provider, ctx context.Context, id string, state, inputs map[string]any) (map[string]any, error) {
	vpcs, ok, err := p.vpnGatewayVpcs(ctx, id)
	if err != nil || !ok {
		return nil, err
	}
	live := ""
	if len(vpcs) > 0 {
		live = vpcs[0]
	}
	return gatewayVpcDrift(live, state, inputs, "vpcId"), nil
}

// vpnDetachWait bounds the wait for a VPN gateway to finish detaching.
const vpnDetachWait = 10 * time.Minute

// waitVpnGatewayDetached waits until the VPN gateway has no attachment
// still detaching (other than to keep): AWS refuses to attach it elsewhere,
// or to delete it, until then.
func (p *Provider) waitVpnGatewayDetached(ctx context.Context, id, keep string) error {
	deadline := time.Now().Add(vpnDetachWait)
	for {
		out, err := p.ec2Client.DescribeVpnGateways(ctx, &ec2.DescribeVpnGatewaysInput{VpnGatewayIds: []string{id}})
		if err != nil {
			return fmt.Errorf("failed to read VPN gateway: %w", err)
		}
		busy := false
		for _, g := range out.VpnGateways {
			for _, a := range g.VpcAttachments {
				if aws.ToString(a.VpcId) != keep && a.State == ec2types.AttachmentStatusDetaching {
					busy = true
				}
			}
		}
		if !busy {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("VPN gateway %s is still detaching after %s", id, vpnDetachWait)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Second):
		}
	}
}
