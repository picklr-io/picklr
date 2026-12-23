package aws

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

// attachmentOption is one option of a transit gateway VPC attachment: its
// input key and how it is read from the live options.
type attachmentOption struct {
	key  string
	get  func(c TransitGatewayAttachmentConfig) *bool
	live func(o *types.TransitGatewayVpcAttachmentOptions) string
}

var attachmentOptions = []attachmentOption{
	{"dns_support", func(c TransitGatewayAttachmentConfig) *bool { return c.DNSSupport },
		func(o *types.TransitGatewayVpcAttachmentOptions) string { return string(o.DnsSupport) }},
	{"ipv6_support", func(c TransitGatewayAttachmentConfig) *bool { return c.IPv6Support },
		func(o *types.TransitGatewayVpcAttachmentOptions) string { return string(o.Ipv6Support) }},
	{"appliance_mode_support", func(c TransitGatewayAttachmentConfig) *bool { return c.ApplianceMode },
		func(o *types.TransitGatewayVpcAttachmentOptions) string { return string(o.ApplianceModeSupport) }},
}

// createOptions returns the options to set on create, nil when none are
// configured.
func (c TransitGatewayAttachmentConfig) createOptions() *types.CreateTransitGatewayVpcAttachmentRequestOptions {
	if c.DNSSupport == nil && c.IPv6Support == nil && c.ApplianceMode == nil {
		return nil
	}
	o := &types.CreateTransitGatewayVpcAttachmentRequestOptions{}
	if c.DNSSupport != nil {
		o.DnsSupport = types.DnsSupportValue(enableValue(*c.DNSSupport))
	}
	if c.IPv6Support != nil {
		o.Ipv6Support = types.Ipv6SupportValue(enableValue(*c.IPv6Support))
	}
	if c.ApplianceMode != nil {
		o.ApplianceModeSupport = types.ApplianceModeSupportValue(enableValue(*c.ApplianceMode))
	}
	return o
}

// subnetChanges returns the subnets to add to and remove from live to
// reach desired.
func subnetChanges(live, desired []string) (add, remove []string) {
	for _, s := range desired {
		if !slices.Contains(live, s) {
			add = append(add, s)
		}
	}
	for _, s := range live {
		if !slices.Contains(desired, s) {
			remove = append(remove, s)
		}
	}
	return add, remove
}

// liveAttachment reads a transit gateway VPC attachment; nil when it is gone.
func (p *Provider) liveAttachment(ctx context.Context, id string) (*types.TransitGatewayVpcAttachment, error) {
	out, err := p.ec2Client.DescribeTransitGatewayVpcAttachments(ctx, &ec2.DescribeTransitGatewayVpcAttachmentsInput{TransitGatewayAttachmentIds: []string{id}})
	if err != nil {
		return nil, err
	}
	for _, a := range out.TransitGatewayVpcAttachments {
		if a.State != types.TransitGatewayAttachmentStateDeleted && a.State != types.TransitGatewayAttachmentStateDeleting {
			return &a, nil
		}
	}
	return nil, nil
}

// updateTransitGatewayAttachment changes an attachment's subnets (diffed
// against the live attachment) and options with
// ModifyTransitGatewayVpcAttachment, and records the applied subnets.
func (p *Provider) updateTransitGatewayAttachment(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired TransitGatewayAttachmentConfig
	var state TransitGatewayAttachmentState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	live, err := p.liveAttachment(ctx, state.ID)
	if err != nil {
		return nil, fmt.Errorf("failed to read tgw attachment: %w", err)
	}
	if live == nil {
		return nil, fmt.Errorf("tgw attachment %s not found", state.ID)
	}
	input := &ec2.ModifyTransitGatewayVpcAttachmentInput{TransitGatewayAttachmentId: aws.String(state.ID)}
	input.AddSubnetIds, input.RemoveSubnetIds = subnetChanges(live.SubnetIds, desired.SubnetIDs)
	opts := &types.ModifyTransitGatewayVpcAttachmentRequestOptions{}
	changed := false
	for _, o := range attachmentOptions {
		want := o.get(desired)
		if want == nil || live.Options == nil || o.live(live.Options) == enableValue(*want) {
			continue
		}
		changed = true
		v := enableValue(*want)
		switch o.key {
		case "dns_support":
			opts.DnsSupport = types.DnsSupportValue(v)
		case "ipv6_support":
			opts.Ipv6Support = types.Ipv6SupportValue(v)
		case "appliance_mode_support":
			opts.ApplianceModeSupport = types.ApplianceModeSupportValue(v)
		}
	}
	if changed {
		input.Options = opts
	}
	if len(input.AddSubnetIds) > 0 || len(input.RemoveSubnetIds) > 0 || changed {
		if _, err := p.ec2Client.ModifyTransitGatewayVpcAttachment(ctx, input); err != nil {
			return nil, fmt.Errorf("failed to modify tgw attachment: %w", err)
		}
	}
	state.SubnetIDs = desired.SubnetIDs
	stateJSON, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	return &pb.ApplyResponse{NewStateJson: stateJSON}, nil
}

// readTransitGatewayAttachmentInputs reads an attachment's subnets and the
// options the configuration sets. Referenced subnets are compared with the
// applied ones recorded in state.
func readTransitGatewayAttachmentInputs(p *Provider, ctx context.Context, id string, state, inputs map[string]any) (map[string]any, error) {
	live, err := p.liveAttachment(ctx, id)
	if err != nil {
		if ok, ferr := found(err); !ok && ferr == nil {
			return nil, nil
		}
		return nil, err
	}
	if live == nil {
		return nil, nil
	}
	var applied TransitGatewayAttachmentState
	if err := remarshal(state, &applied); err != nil {
		return nil, err
	}
	out := map[string]any{}
	if !hasReference(inputs["subnet_ids"]) {
		out["subnet_ids"] = liveList(live.SubnetIds, inputs["subnet_ids"])
	} else if applied.SubnetIDs != nil && !sameStringSet(live.SubnetIds, applied.SubnetIDs) {
		out["subnet_ids"] = liveList(live.SubnetIds, nil)
	}
	if live.Options != nil {
		for _, o := range attachmentOptions {
			if inputs[o.key] != nil {
				out[o.key] = o.live(live.Options) == "enable"
			}
		}
	}
	return out, nil
}
