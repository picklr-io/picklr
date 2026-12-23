package aws

import (
	"context"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

// transitGatewayOption is a transit gateway on/off option: its input key,
// AWS's default, and how to read and set it.
type transitGatewayOption struct {
	key  string
	def  bool
	get  func(*TransitGatewayConfig) *bool
	live func(*ec2types.TransitGatewayOptions) string
}

var transitGatewayOptions = []transitGatewayOption{
	{"dns_support", true, func(c *TransitGatewayConfig) *bool { return c.DnsSupport },
		func(o *ec2types.TransitGatewayOptions) string { return string(o.DnsSupport) }},
	{"vpn_ecmp_support", true, func(c *TransitGatewayConfig) *bool { return c.VpnEcmpSupport },
		func(o *ec2types.TransitGatewayOptions) string { return string(o.VpnEcmpSupport) }},
	{"auto_accept_shared_attachments", false, func(c *TransitGatewayConfig) *bool { return c.AutoAcceptSharedAttachments },
		func(o *ec2types.TransitGatewayOptions) string { return string(o.AutoAcceptSharedAttachments) }},
	{"default_route_table_association", true, func(c *TransitGatewayConfig) *bool { return c.DefaultRouteTableAssociation },
		func(o *ec2types.TransitGatewayOptions) string { return string(o.DefaultRouteTableAssociation) }},
	{"default_route_table_propagation", true, func(c *TransitGatewayConfig) *bool { return c.DefaultRouteTablePropagation },
		func(o *ec2types.TransitGatewayOptions) string { return string(o.DefaultRouteTablePropagation) }},
}

// enableValue returns AWS's "enable"/"disable" for b.
func enableValue(b bool) string {
	if b {
		return "enable"
	}
	return "disable"
}

// changedOptions returns the options whose value changes from prior to c,
// with their new values; a removed option goes back to AWS's default.
func (c TransitGatewayConfig) changedOptions(prior TransitGatewayConfig) map[string]string {
	out := map[string]string{}
	for _, o := range transitGatewayOptions {
		if changed, v := dnsChange(o.get(&prior), o.get(&c), o.def); changed {
			out[o.key] = enableValue(v)
		}
	}
	return out
}

// requestOptions returns the create options for the settings that change
// from prior (all configured ones, on create), or nil when none do.
func (c TransitGatewayConfig) requestOptions(prior TransitGatewayConfig) *ec2types.TransitGatewayRequestOptions {
	changed := c.changedOptions(prior)
	if len(changed) == 0 {
		return nil
	}
	o := &ec2types.TransitGatewayRequestOptions{}
	for k, v := range changed {
		switch k {
		case "dns_support":
			o.DnsSupport = ec2types.DnsSupportValue(v)
		case "vpn_ecmp_support":
			o.VpnEcmpSupport = ec2types.VpnEcmpSupportValue(v)
		case "auto_accept_shared_attachments":
			o.AutoAcceptSharedAttachments = ec2types.AutoAcceptSharedAttachmentsValue(v)
		case "default_route_table_association":
			o.DefaultRouteTableAssociation = ec2types.DefaultRouteTableAssociationValue(v)
		case "default_route_table_propagation":
			o.DefaultRouteTablePropagation = ec2types.DefaultRouteTablePropagationValue(v)
		}
	}
	return o
}

// updateTransitGateway changes a transit gateway's description and options
// with ModifyTransitGateway. Tags change through the EC2 tag updater (see
// withTags).
func (p *Provider) updateTransitGateway(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired TransitGatewayConfig
	var state TransitGatewayState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	input := &ec2.ModifyTransitGatewayInput{TransitGatewayId: &state.ID}
	modify := false
	if prior.Description != desired.Description {
		input.Description = &desired.Description
		modify = true
	}
	if req := desired.requestOptions(prior); req != nil {
		input.Options = &ec2types.ModifyTransitGatewayOptions{
			DnsSupport:                   req.DnsSupport,
			VpnEcmpSupport:               req.VpnEcmpSupport,
			AutoAcceptSharedAttachments:  req.AutoAcceptSharedAttachments,
			DefaultRouteTableAssociation: req.DefaultRouteTableAssociation,
			DefaultRouteTablePropagation: req.DefaultRouteTablePropagation,
		}
		modify = true
	}
	if modify {
		if _, err := p.ec2Client.ModifyTransitGateway(ctx, input); err != nil {
			return nil, fmt.Errorf("failed to modify transit gateway: %w", err)
		}
	}
	return unchanged(req)
}

// readTransitGatewayInputs reads a transit gateway's description and the
// options that are configured.
func readTransitGatewayInputs(p *Provider, ctx context.Context, id string, _, inputs map[string]any) (map[string]any, error) {
	out, err := p.ec2Client.DescribeTransitGateways(ctx, &ec2.DescribeTransitGatewaysInput{TransitGatewayIds: []string{id}})
	if err != nil {
		if ok, ferr := found(err); !ok && ferr == nil {
			return nil, nil
		}
		return nil, err
	}
	if len(out.TransitGateways) == 0 {
		return nil, nil
	}
	tg := out.TransitGateways[0]
	live := map[string]any{
		"description": unlessDefault(aws.ToString(tg.Description), "", inputs["description"]),
	}
	if tg.Options != nil {
		for _, o := range transitGatewayOptions {
			if inputs[o.key] != nil {
				live[o.key] = o.live(tg.Options) == "enable"
			}
		}
	}
	return live, nil
}
