package aws

import (
	"context"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

// createInput returns the CreateRoute input for the route.
func (r RouteConfig) createInput(table string) *ec2.CreateRouteInput {
	return &ec2.CreateRouteInput{
		RouteTableId:         &table,
		DestinationCidrBlock: aws.String(r.DestinationCidrBlock),
		GatewayId:            r.GatewayID,
		NatGatewayId:         r.NatGatewayID,
	}
}

// replaceInput returns the ReplaceRoute input for the route.
func (r RouteConfig) replaceInput(table string) *ec2.ReplaceRouteInput {
	return &ec2.ReplaceRouteInput{
		RouteTableId:         &table,
		DestinationCidrBlock: aws.String(r.DestinationCidrBlock),
		GatewayId:            r.GatewayID,
		NatGatewayId:         r.NatGatewayID,
	}
}

// sameTarget reports whether two routes send traffic to the same place.
func (r RouteConfig) sameTarget(o RouteConfig) bool {
	return aws.ToString(r.GatewayID) == aws.ToString(o.GatewayID) &&
		aws.ToString(r.NatGatewayID) == aws.ToString(o.NatGatewayID)
}

// routeChanges returns the routes to create and replace, and the
// destinations to delete, to turn live into desired.
func routeChanges(live, desired []RouteConfig) (create, replace []RouteConfig, remove []string) {
	old := map[string]RouteConfig{}
	for _, r := range live {
		old[r.DestinationCidrBlock] = r
	}
	kept := map[string]bool{}
	for _, r := range desired {
		kept[r.DestinationCidrBlock] = true
		o, ok := old[r.DestinationCidrBlock]
		switch {
		case !ok:
			create = append(create, r)
		case !o.sameTarget(r):
			replace = append(replace, r)
		}
	}
	for _, r := range live {
		if !kept[r.DestinationCidrBlock] {
			remove = append(remove, r.DestinationCidrBlock)
		}
	}
	return create, replace, remove
}

// liveRoutes returns the IPv4 routes added to a route table with CreateRoute,
// leaving out the VPC's local route and propagated routes, which Picklr
// doesn't manage.
func (p *Provider) liveRoutes(ctx context.Context, id string) ([]RouteConfig, error) {
	out, err := p.ec2Client.DescribeRouteTables(ctx, &ec2.DescribeRouteTablesInput{RouteTableIds: []string{id}})
	if err != nil {
		return nil, err
	}
	if len(out.RouteTables) == 0 {
		return nil, fmt.Errorf("route table %s not found", id)
	}
	var routes []RouteConfig
	for _, r := range out.RouteTables[0].Routes {
		if r.DestinationCidrBlock == nil || aws.ToString(r.GatewayId) == "local" ||
			(r.Origin != "" && r.Origin != ec2types.RouteOriginCreateRoute) {
			continue
		}
		route := RouteConfig{DestinationCidrBlock: aws.ToString(r.DestinationCidrBlock)}
		if r.GatewayId != nil {
			route.GatewayID = r.GatewayId
		}
		if r.NatGatewayId != nil {
			route.NatGatewayID = r.NatGatewayId
		}
		routes = append(routes, route)
	}
	return routes, nil
}

// updateRouteTable creates, replaces and deletes the routes that differ from
// the live table, so the table keeps its ID and subnet associations. Tags
// change through the EC2 tag updater (see withTags).
func (p *Provider) updateRouteTable(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired RouteTableConfig
	var state RouteTableState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	live, err := p.liveRoutes(ctx, state.ID)
	if err != nil {
		return nil, fmt.Errorf("failed to read routes: %w", err)
	}
	create, replace, remove := routeChanges(live, desired.Routes)
	for _, dest := range remove {
		if _, err := p.ec2Client.DeleteRoute(ctx, &ec2.DeleteRouteInput{RouteTableId: &state.ID, DestinationCidrBlock: aws.String(dest)}); err != nil {
			return nil, fmt.Errorf("failed to delete route to %s: %w", dest, err)
		}
	}
	for _, r := range replace {
		if _, err := p.ec2Client.ReplaceRoute(ctx, r.replaceInput(state.ID)); err != nil {
			return nil, fmt.Errorf("failed to replace route to %s: %w", r.DestinationCidrBlock, err)
		}
	}
	for _, r := range create {
		if _, err := p.ec2Client.CreateRoute(ctx, r.createInput(state.ID)); err != nil {
			return nil, fmt.Errorf("failed to create route to %s: %w", r.DestinationCidrBlock, err)
		}
	}
	state.Routes = desired.Routes
	return marshalNewState(state)
}

// sameRoutes reports whether two route lists hold the same routes, in any
// order.
func sameRoutes(a, b []RouteConfig) bool {
	create, replace, remove := routeChanges(a, b)
	return len(create) == 0 && len(replace) == 0 && len(remove) == 0
}

// readRouteTableInputs reads a route table's routes, in the recorded order.
// Routes whose configuration holds references (gateway IDs usually do) are
// compared with the resolved routes recorded at the last apply instead: when
// they match there is no drift, otherwise the live routes are returned.
func readRouteTableInputs(p *Provider, ctx context.Context, id string, state, inputs map[string]any) (map[string]any, error) {
	var applied RouteTableState
	if err := remarshal(state, &applied); err != nil {
		return nil, err
	}
	if hasReference(inputs["routes"]) && applied.Routes == nil {
		return map[string]any{}, nil
	}
	live, err := p.liveRoutes(ctx, id)
	if err != nil {
		if ok, ferr := found(err); !ok && ferr == nil {
			return nil, nil
		}
		return nil, err
	}
	if hasReference(inputs["routes"]) && sameRoutes(live, applied.Routes) {
		return map[string]any{}, nil
	}
	var recorded []RouteConfig
	if err := remarshal(inputs["routes"], &recorded); err != nil {
		return nil, err
	}
	if len(live) == 0 && inputs["routes"] == nil {
		return map[string]any{}, nil
	}
	byDest := map[string]RouteConfig{}
	for _, r := range live {
		byDest[r.DestinationCidrBlock] = r
	}
	routes := []any{}
	seen := map[string]bool{}
	add := func(r RouteConfig) {
		seen[r.DestinationCidrBlock] = true
		routes = append(routes, map[string]any{
			"destinationCidrBlock": r.DestinationCidrBlock,
			"gatewayId":            optionalAny(r.GatewayID),
			"natGatewayId":         optionalAny(r.NatGatewayID),
		})
	}
	for _, r := range recorded {
		if l, ok := byDest[r.DestinationCidrBlock]; ok {
			add(l)
		}
	}
	for _, r := range live {
		if !seen[r.DestinationCidrBlock] {
			add(r)
		}
	}
	return map[string]any{"routes": routes}, nil
}

// optionalAny returns *s, or nil when s is nil.
func optionalAny(s *string) any {
	if s == nil {
		return nil
	}
	return *s
}
