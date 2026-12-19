package aws

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/apigateway"
	"github.com/aws/aws-sdk-go-v2/service/apigateway/types"
	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

type RestApiConfig struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

type RestApiState struct {
	Name           string `json:"name"`
	ID             string `json:"id"`
	RootResourceID string `json:"root_resource_id,omitempty"`
}

type ApiResourceConfig struct {
	RestApiID string `json:"rest_api_id"`
	ParentID  string `json:"parent_id"`
	PathPart  string `json:"path_part"`
}

type ApiResourceState struct {
	ID        string `json:"id"`
	RestApiID string `json:"rest_api_id,omitempty"`
}

type MethodConfig struct {
	RestApiID     string `json:"rest_api_id"`
	ResourceID    string `json:"resource_id"`
	HttpMethod    string `json:"http_method"`
	Authorization string `json:"authorization"`
}

type MethodState struct {
	ID         string `json:"id"` // Unique ID for method (RestApiID + ResourceID + HttpMethod)
	RestApiID  string `json:"rest_api_id,omitempty"`
	ResourceID string `json:"resource_id,omitempty"`
	HttpMethod string `json:"http_method,omitempty"`
}

type DeploymentConfig struct {
	RestApiID string `json:"rest_api_id"`
	StageName string `json:"stage_name"`
}

type DeploymentState struct {
	ID        string `json:"id"`
	RestApiID string `json:"rest_api_id,omitempty"`
	StageName string `json:"stage_name,omitempty"`
}

func (p *Provider) applyRestApi(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	if req.DesiredConfigJson == nil {
		var prior RestApiState
		if err := json.Unmarshal(req.PriorStateJson, &prior); err != nil {
			return nil, fmt.Errorf("failed to unmarshal prior state: %w", err)
		}
		if prior.ID != "" {
			_, err := p.apigatewayClient.DeleteRestApi(ctx, &apigateway.DeleteRestApiInput{
				RestApiId: &prior.ID,
			})
			if err != nil {
				return nil, fmt.Errorf("failed to delete rest api: %w", err)
			}
		}
		return &pb.ApplyResponse{}, nil
	}

	var desired RestApiConfig
	if err := decodeDesired(req.DesiredConfigJson, &desired); err != nil {
		return nil, fmt.Errorf("failed to unmarshal desired: %w", err)
	}

	resp, err := p.apigatewayClient.CreateRestApi(ctx, &apigateway.CreateRestApiInput{
		Name:        &desired.Name,
		Description: &desired.Description,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to create rest api: %w", err)
	}

	newState := RestApiState{
		Name:           aws.ToString(resp.Name),
		ID:             aws.ToString(resp.Id),
		RootResourceID: aws.ToString(resp.RootResourceId),
	}
	stateJSON, _ := json.Marshal(newState)

	return &pb.ApplyResponse{NewStateJson: stateJSON}, nil
}

func (p *Provider) applyApiResource(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	if req.DesiredConfigJson == nil {
		var prior ApiResourceState
		if err := json.Unmarshal(req.PriorStateJson, &prior); err != nil {
			return nil, fmt.Errorf("failed to unmarshal prior state: %w", err)
		}
		if prior.ID != "" && prior.RestApiID != "" {
			_, err := p.apigatewayClient.DeleteResource(ctx, &apigateway.DeleteResourceInput{
				RestApiId: &prior.RestApiID, ResourceId: &prior.ID,
			})
			if err != nil && !isAPIGatewayNotFound(err) {
				return nil, fmt.Errorf("failed to delete resource: %w", err)
			}
		}
		return &pb.ApplyResponse{}, nil
	}

	var desired ApiResourceConfig
	if err := decodeDesired(req.DesiredConfigJson, &desired); err != nil {
		return nil, fmt.Errorf("failed to unmarshal desired: %w", err)
	}

	resp, err := p.apigatewayClient.CreateResource(ctx, &apigateway.CreateResourceInput{
		RestApiId: &desired.RestApiID,
		ParentId:  &desired.ParentID,
		PathPart:  &desired.PathPart,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to create resource: %w", err)
	}

	newState := ApiResourceState{
		ID:        aws.ToString(resp.Id),
		RestApiID: desired.RestApiID,
	}
	stateJSON, _ := json.Marshal(newState)

	return &pb.ApplyResponse{NewStateJson: stateJSON}, nil
}

func (p *Provider) applyMethod(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	if req.DesiredConfigJson == nil {
		var prior MethodState
		if err := json.Unmarshal(req.PriorStateJson, &prior); err != nil {
			return nil, fmt.Errorf("failed to unmarshal prior state: %w", err)
		}
		if prior.RestApiID != "" {
			_, err := p.apigatewayClient.DeleteMethod(ctx, &apigateway.DeleteMethodInput{
				RestApiId: &prior.RestApiID, ResourceId: &prior.ResourceID, HttpMethod: &prior.HttpMethod,
			})
			if err != nil && !isAPIGatewayNotFound(err) {
				return nil, fmt.Errorf("failed to delete method: %w", err)
			}
		}
		return &pb.ApplyResponse{}, nil
	}

	var desired MethodConfig
	if err := decodeDesired(req.DesiredConfigJson, &desired); err != nil {
		return nil, fmt.Errorf("failed to unmarshal desired: %w", err)
	}

	_, err := p.apigatewayClient.PutMethod(ctx, &apigateway.PutMethodInput{
		RestApiId:         &desired.RestApiID,
		ResourceId:        &desired.ResourceID,
		HttpMethod:        &desired.HttpMethod,
		AuthorizationType: &desired.Authorization,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to put method: %w", err)
	}

	newState := MethodState{
		ID:         fmt.Sprintf("%s-%s-%s", desired.RestApiID, desired.ResourceID, desired.HttpMethod),
		RestApiID:  desired.RestApiID,
		ResourceID: desired.ResourceID,
		HttpMethod: desired.HttpMethod,
	}
	stateJSON, _ := json.Marshal(newState)

	return &pb.ApplyResponse{NewStateJson: stateJSON}, nil
}

func (p *Provider) applyDeployment(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	if req.DesiredConfigJson == nil {
		var prior DeploymentState
		if err := json.Unmarshal(req.PriorStateJson, &prior); err != nil {
			return nil, fmt.Errorf("failed to unmarshal prior state: %w", err)
		}
		if prior.RestApiID != "" {
			// A deployment can't be deleted while a stage points at it.
			if prior.StageName != "" {
				_, err := p.apigatewayClient.DeleteStage(ctx, &apigateway.DeleteStageInput{
					RestApiId: &prior.RestApiID, StageName: &prior.StageName,
				})
				if err != nil && !isAPIGatewayNotFound(err) {
					return nil, fmt.Errorf("failed to delete stage: %w", err)
				}
			}
			_, err := p.apigatewayClient.DeleteDeployment(ctx, &apigateway.DeleteDeploymentInput{
				RestApiId: &prior.RestApiID, DeploymentId: &prior.ID,
			})
			if err != nil && !isAPIGatewayNotFound(err) {
				return nil, fmt.Errorf("failed to delete deployment: %w", err)
			}
		}
		return &pb.ApplyResponse{}, nil
	}

	var desired DeploymentConfig
	if err := decodeDesired(req.DesiredConfigJson, &desired); err != nil {
		return nil, fmt.Errorf("failed to unmarshal desired: %w", err)
	}

	resp, err := p.apigatewayClient.CreateDeployment(ctx, &apigateway.CreateDeploymentInput{
		RestApiId: &desired.RestApiID,
		StageName: &desired.StageName,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to create deployment: %w", err)
	}

	newState := DeploymentState{
		ID:        aws.ToString(resp.Id),
		RestApiID: desired.RestApiID,
		StageName: desired.StageName,
	}
	stateJSON, _ := json.Marshal(newState)

	return &pb.ApplyResponse{NewStateJson: stateJSON}, nil
}

type IntegrationConfig struct {
	RestApiID             string `json:"rest_api_id"`
	ResourceID            string `json:"resource_id"`
	HttpMethod            string `json:"http_method"`
	Type                  string `json:"type"`
	IntegrationHttpMethod string `json:"integration_http_method"`
	Uri                   string `json:"uri"`
}

type IntegrationState = MethodState

func (p *Provider) applyIntegration(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	if req.DesiredConfigJson == nil {
		var prior IntegrationState
		if err := json.Unmarshal(req.PriorStateJson, &prior); err != nil {
			return nil, fmt.Errorf("failed to unmarshal prior state: %w", err)
		}
		if prior.RestApiID != "" {
			_, err := p.apigatewayClient.DeleteIntegration(ctx, &apigateway.DeleteIntegrationInput{
				RestApiId: &prior.RestApiID, ResourceId: &prior.ResourceID, HttpMethod: &prior.HttpMethod,
			})
			if err != nil && !isAPIGatewayNotFound(err) {
				return nil, fmt.Errorf("failed to delete integration: %w", err)
			}
		}
		return &pb.ApplyResponse{}, nil
	}

	var desired IntegrationConfig
	if err := decodeDesired(req.DesiredConfigJson, &desired); err != nil {
		return nil, fmt.Errorf("failed to unmarshal desired: %w", err)
	}

	input := &apigateway.PutIntegrationInput{
		RestApiId:  &desired.RestApiID,
		ResourceId: &desired.ResourceID,
		HttpMethod: &desired.HttpMethod,
		Type:       types.IntegrationType(desired.Type),
	}

	if desired.IntegrationHttpMethod != "" {
		input.IntegrationHttpMethod = &desired.IntegrationHttpMethod
	}
	if desired.Uri != "" {
		input.Uri = &desired.Uri
	}

	_, err := p.apigatewayClient.PutIntegration(ctx, input)
	if err != nil {
		return nil, fmt.Errorf("failed to put integration: %w", err)
	}

	newState := IntegrationState{
		ID:         fmt.Sprintf("%s-%s-%s", desired.RestApiID, desired.ResourceID, desired.HttpMethod),
		RestApiID:  desired.RestApiID,
		ResourceID: desired.ResourceID,
		HttpMethod: desired.HttpMethod,
	}
	stateJSON, _ := json.Marshal(newState)

	return &pb.ApplyResponse{NewStateJson: stateJSON}, nil
}

// isAPIGatewayNotFound reports whether err means the object is already gone,
// for example because its REST API was deleted first.
func isAPIGatewayNotFound(err error) bool {
	var nf *types.NotFoundException
	return errors.As(err, &nf)
}
