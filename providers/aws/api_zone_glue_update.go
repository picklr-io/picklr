package aws

import (
	"context"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/apigateway"
	apigatewaytypes "github.com/aws/aws-sdk-go-v2/service/apigateway/types"
	"github.com/aws/aws-sdk-go-v2/service/glue"
	gluetypes "github.com/aws/aws-sdk-go-v2/service/glue/types"
	"github.com/aws/aws-sdk-go-v2/service/route53"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

// updateRestApi changes a REST API's description with UpdateRestApi. Its
// name is also its Picklr name, so a new name is a new resource.
func (p *Provider) updateRestApi(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired RestApiConfig
	var state RestApiState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	if _, err := p.apigatewayClient.UpdateRestApi(ctx, &apigateway.UpdateRestApiInput{
		RestApiId: &state.ID,
		PatchOperations: []apigatewaytypes.PatchOperation{{
			Op: apigatewaytypes.OpReplace, Path: aws.String("/description"), Value: &desired.Description,
		}},
	}); err != nil {
		return nil, fmt.Errorf("failed to update rest api: %w", err)
	}
	return unchanged(req)
}

// readRestApiInputs reads a REST API's description when configured.
func readRestApiInputs(p *Provider, ctx context.Context, id string, _, inputs map[string]any) (map[string]any, error) {
	out, err := p.apigatewayClient.GetRestApi(ctx, &apigateway.GetRestApiInput{RestApiId: &id})
	if err != nil {
		if ok, ferr := found(err); !ok && ferr == nil {
			return nil, nil
		}
		return nil, err
	}
	live := map[string]any{}
	if inputs["description"] != nil {
		live["description"] = aws.ToString(out.Description)
	}
	return live, nil
}

// updateHostedZone changes a hosted zone's comment with
// UpdateHostedZoneComment.
func (p *Provider) updateHostedZone(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired HostedZoneConfig
	var state HostedZoneState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	if _, err := p.route53Client.UpdateHostedZoneComment(ctx, &route53.UpdateHostedZoneCommentInput{
		Id: &state.ID, Comment: &desired.Comment,
	}); err != nil {
		return nil, fmt.Errorf("failed to update hosted zone comment: %w", err)
	}
	return unchanged(req)
}

// readHostedZoneInputs reads a hosted zone's comment when configured.
func readHostedZoneInputs(p *Provider, ctx context.Context, id string, _, inputs map[string]any) (map[string]any, error) {
	out, err := p.route53Client.GetHostedZone(ctx, &route53.GetHostedZoneInput{Id: &id})
	if err != nil {
		if ok, ferr := found(err); !ok && ferr == nil {
			return nil, nil
		}
		return nil, err
	}
	live := map[string]any{}
	if inputs["comment"] != nil {
		comment := ""
		if out.HostedZone != nil && out.HostedZone.Config != nil {
			comment = aws.ToString(out.HostedZone.Config.Comment)
		}
		live["comment"] = comment
	}
	return live, nil
}

// updateCatalogDatabase changes a Glue database's description and location
// with UpdateDatabase. Its name is also its Picklr name, so a new name is a
// new resource.
func (p *Provider) updateCatalogDatabase(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired CatalogDatabaseConfig
	var state CatalogDatabaseState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	input := &gluetypes.DatabaseInput{Name: &state.Name}
	if desired.Description != "" {
		input.Description = &desired.Description
	}
	if desired.LocationUri != "" {
		input.LocationUri = &desired.LocationUri
	}
	if _, err := p.glueClient.UpdateDatabase(ctx, &glue.UpdateDatabaseInput{Name: &state.Name, DatabaseInput: input}); err != nil {
		return nil, fmt.Errorf("failed to update glue database: %w", err)
	}
	return unchanged(req)
}

// readCatalogDatabaseInputs reads a Glue database's description and
// location when configured.
func readCatalogDatabaseInputs(p *Provider, ctx context.Context, name string, _, inputs map[string]any) (map[string]any, error) {
	out, err := p.glueClient.GetDatabase(ctx, &glue.GetDatabaseInput{Name: &name})
	if err != nil {
		if ok, ferr := found(err); !ok && ferr == nil {
			return nil, nil
		}
		return nil, err
	}
	live := map[string]any{}
	if inputs["description"] != nil {
		live["description"] = aws.ToString(out.Database.Description)
	}
	if inputs["location_uri"] != nil {
		live["location_uri"] = aws.ToString(out.Database.LocationUri)
	}
	return live, nil
}
