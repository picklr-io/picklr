package aws

import (
	"context"
	"fmt"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/apigatewayv2"
	"github.com/aws/aws-sdk-go-v2/service/apigatewayv2/types"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

// updateRouteV2 changes a route's key, target, authorization and operation
// name with UpdateRoute. Removed optional settings are cleared.
func (p *Provider) updateRouteV2(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired RouteV2Config
	var state RouteV2State
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	target := desired.target()
	out, err := p.apigatewayv2Client.UpdateRoute(ctx, &apigatewayv2.UpdateRouteInput{
		ApiId:             &state.ApiId,
		RouteId:           &state.RouteId,
		RouteKey:          &desired.RouteKey,
		Target:            &target,
		AuthorizationType: types.AuthorizationType(desired.AuthorizationType),
		AuthorizerId:      &desired.AuthorizerId,
		OperationName:     &desired.OperationName,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to update route: %w", err)
	}
	state.RouteKey = aws.ToString(out.RouteKey)
	state.Target = target
	return marshalNewState(state)
}

// readRouteV2Inputs reads a route's key, authorization type and the
// configured target, authorizer and operation name. A target or authorizer
// set by reference is compared with the value applied last (the target) or
// skipped (the authorizer).
func readRouteV2Inputs(p *Provider, ctx context.Context, _ string, state, inputs map[string]any) (map[string]any, error) {
	s := stateAttrs(state)
	out, err := p.apigatewayv2Client.GetRoute(ctx, &apigatewayv2.GetRouteInput{ApiId: aws.String(s.get("apiId")), RouteId: aws.String(s.get("routeId"))})
	if err != nil {
		if ok, ferr := found(err); !ok && ferr == nil {
			return nil, nil
		}
		return nil, err
	}
	live := map[string]any{
		"route_key":          aws.ToString(out.RouteKey),
		"authorization_type": string(out.AuthorizationType),
	}
	target := aws.ToString(out.Target)
	switch {
	case inputs["integration_id"] != nil:
		id, isIntegration := strings.CutPrefix(target, "integrations/")
		if !hasReference(inputs["integration_id"]) {
			live["integration_id"] = id
		} else if target != s.get("target") || !isIntegration {
			// Drifted from the applied integration: the live ID differs
			// from the reference, so the next plan restores it.
			live["integration_id"] = id
		}
	case inputs["target"] != nil:
		if !hasReference(inputs["target"]) {
			live["target"] = target
		}
	case target != "":
		live["target"] = target
	}
	if inputs["authorizer_id"] != nil && !hasReference(inputs["authorizer_id"]) {
		live["authorizer_id"] = aws.ToString(out.AuthorizerId)
	}
	if inputs["operation_name"] != nil {
		live["operation_name"] = aws.ToString(out.OperationName)
	}
	return live, nil
}

// updateIntegrationV2 changes an integration's URI, method, passthrough
// behavior, connection, payload format version and timeout with
// UpdateIntegration. Its type forces a new integration.
func (p *Provider) updateIntegrationV2(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired IntegrationV2Config
	var state IntegrationV2State
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	input := &apigatewayv2.UpdateIntegrationInput{
		ApiId:                &state.ApiId,
		IntegrationId:        &state.IntegrationId,
		IntegrationUri:       optional(desired.IntegrationUri),
		IntegrationMethod:    optional(desired.IntegrationMethod),
		PassthroughBehavior:  types.PassthroughBehavior(desired.PassthroughBehavior),
		ConnectionType:       types.ConnectionType(desired.ConnectionType),
		ConnectionId:         optional(desired.ConnectionId),
		PayloadFormatVersion: optional(desired.PayloadFormatVersion),
		TimeoutInMillis:      desired.TimeoutInMillis,
	}
	if _, err := p.apigatewayv2Client.UpdateIntegration(ctx, input); err != nil {
		return nil, fmt.Errorf("failed to update integration: %w", err)
	}
	return unchanged(req)
}

// readIntegrationV2Inputs reads an integration's configured settings,
// skipping ones set by reference (a Lambda ARN URI, a VPC link ID).
func readIntegrationV2Inputs(p *Provider, ctx context.Context, _ string, state, inputs map[string]any) (map[string]any, error) {
	s := stateAttrs(state)
	out, err := p.apigatewayv2Client.GetIntegration(ctx, &apigatewayv2.GetIntegrationInput{ApiId: aws.String(s.get("apiId")), IntegrationId: aws.String(s.get("integrationId"))})
	if err != nil {
		if ok, ferr := found(err); !ok && ferr == nil {
			return nil, nil
		}
		return nil, err
	}
	live := map[string]any{}
	set := func(key string, v any) {
		if inputs[key] != nil && !hasReference(inputs[key]) {
			live[key] = v
		}
	}
	set("integration_uri", aws.ToString(out.IntegrationUri))
	set("integration_method", aws.ToString(out.IntegrationMethod))
	set("passthrough_behavior", string(out.PassthroughBehavior))
	set("connection_type", string(out.ConnectionType))
	set("connection_id", aws.ToString(out.ConnectionId))
	set("payload_format_version", aws.ToString(out.PayloadFormatVersion))
	if out.TimeoutInMillis != nil {
		set("timeout_in_millis", aws.ToInt32(out.TimeoutInMillis))
	}
	return live, nil
}
