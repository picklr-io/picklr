package aws

import (
	"context"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/apigatewayv2"
	"github.com/aws/aws-sdk-go-v2/service/apigatewayv2/types"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

func (c *CorsConfig) cors() *types.Cors {
	if c == nil {
		return nil
	}
	return &types.Cors{
		AllowOrigins:     c.AllowOrigins,
		AllowMethods:     c.AllowMethods,
		AllowHeaders:     c.AllowHeaders,
		ExposeHeaders:    c.ExposeHeaders,
		MaxAge:           c.MaxAge,
		AllowCredentials: aws.Bool(c.AllowCredentials),
	}
}

// updateApiV2 changes an HTTP or WebSocket API's name, description, CORS
// configuration and default endpoint with UpdateApi, keeping its ID,
// endpoint URL, routes and integrations. Removing corsConfiguration deletes
// it. Tags change through the API's tagger (see withTags).
func (p *Provider) updateApiV2(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired ApiV2Config
	var state ApiV2State
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	input := &apigatewayv2.UpdateApiInput{
		ApiId:                     &state.ApiId,
		Name:                      aws.String(desired.ApiName),
		Description:               aws.String(desired.Description),
		DisableExecuteApiEndpoint: aws.Bool(desired.DisableExecuteApiEndpoint),
		CorsConfiguration:         desired.CorsConfiguration.cors(),
	}
	if _, err := p.apigatewayv2Client.UpdateApi(ctx, input); err != nil {
		return nil, fmt.Errorf("failed to update API: %w", err)
	}
	if desired.CorsConfiguration == nil && prior.CorsConfiguration != nil {
		_, err := p.apigatewayv2Client.DeleteCorsConfiguration(ctx, &apigatewayv2.DeleteCorsConfigurationInput{ApiId: &state.ApiId})
		if err != nil {
			if ok, ferr := found(err); ok || ferr != nil {
				return nil, fmt.Errorf("failed to delete CORS configuration: %w", err)
			}
		}
	}
	state.Name = desired.ApiName
	return marshalNewState(state)
}

// readApiV2Inputs reads an API's live name, description, CORS configuration
// and default endpoint setting.
func readApiV2Inputs(p *Provider, ctx context.Context, id string, _, inputs map[string]any) (map[string]any, error) {
	out, err := p.apigatewayv2Client.GetApi(ctx, &apigatewayv2.GetApiInput{ApiId: &id})
	if err != nil {
		if ok, ferr := found(err); !ok && ferr == nil {
			return nil, nil
		}
		return nil, err
	}
	live := map[string]any{
		"api_name":                     aws.ToString(out.Name),
		"disable_execute_api_endpoint": aws.ToBool(out.DisableExecuteApiEndpoint),
	}
	if d := aws.ToString(out.Description); d != "" || inputs["description"] != nil {
		live["description"] = d
	}
	recorded, _ := inputs["cors_configuration"].(map[string]any)
	if c := out.CorsConfiguration; c != nil {
		cors := map[string]any{
			"allow_origins":     liveList(c.AllowOrigins, recorded["allow_origins"]),
			"allow_methods":     liveList(c.AllowMethods, recorded["allow_methods"]),
			"allow_headers":     liveList(c.AllowHeaders, recorded["allow_headers"]),
			"expose_headers":    liveList(c.ExposeHeaders, recorded["expose_headers"]),
			"max_age":           nil,
			"allow_credentials": aws.ToBool(c.AllowCredentials),
		}
		if c.MaxAge != nil {
			cors["max_age"] = *c.MaxAge
		}
		live["cors_configuration"] = cors
	} else {
		live["cors_configuration"] = nil
	}
	return live, nil
}
