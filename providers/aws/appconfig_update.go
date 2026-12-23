package aws

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/appconfig"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

// updateAppConfigApplication changes an application's description with
// UpdateApplication; a removed description is cleared. Tags change through
// its tagger.
func (p *Provider) updateAppConfigApplication(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired AppConfigApplicationConfig
	var state AppConfigApplicationState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	if prior.Description != desired.Description {
		_, err := p.appconfigClient.UpdateApplication(ctx, &appconfig.UpdateApplicationInput{
			ApplicationId: aws.String(state.Id), Description: aws.String(desired.Description),
		})
		if err != nil {
			return nil, fmt.Errorf("failed to update application: %w", err)
		}
	}
	return unchanged(req)
}

// readAppConfigApplicationInputs reads an application's description.
func readAppConfigApplicationInputs(p *Provider, ctx context.Context, id string, _, inputs map[string]any) (map[string]any, error) {
	out, err := p.appconfigClient.GetApplication(ctx, &appconfig.GetApplicationInput{ApplicationId: aws.String(id)})
	if err != nil {
		if ok, ferr := found(err); !ok && ferr == nil {
			return nil, nil
		}
		return nil, err
	}
	return map[string]any{"description": unlessDefault(aws.ToString(out.Description), "", inputs["description"])}, nil
}

// profileRoleRemoved forces a new configuration profile when its retrieval
// role is removed: AppConfig can change the role but not clear it.
func profileRoleRemoved(prior, desired []byte) []string {
	var a, b AppConfigProfileConfig
	if json.Unmarshal(prior, &a) != nil || json.Unmarshal(desired, &b) != nil {
		return nil
	}
	if a.RetrievalRoleArn != "" && b.RetrievalRoleArn == "" {
		return []string{"retrieval_role_arn"}
	}
	return nil
}

// updateAppConfigProfile changes a configuration profile's description and
// retrieval role with UpdateConfigurationProfile. Tags change through its
// tagger.
func (p *Provider) updateAppConfigProfile(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired AppConfigProfileConfig
	var state AppConfigProfileState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	input := &appconfig.UpdateConfigurationProfileInput{
		ApplicationId:          aws.String(state.ApplicationId),
		ConfigurationProfileId: aws.String(state.Id),
	}
	changed := false
	if prior.Description != desired.Description {
		input.Description = aws.String(desired.Description)
		changed = true
	}
	if prior.RetrievalRoleArn != desired.RetrievalRoleArn && desired.RetrievalRoleArn != "" {
		input.RetrievalRoleArn = aws.String(desired.RetrievalRoleArn)
		changed = true
	}
	if changed {
		if _, err := p.appconfigClient.UpdateConfigurationProfile(ctx, input); err != nil {
			return nil, fmt.Errorf("failed to update configuration profile: %w", err)
		}
	}
	return unchanged(req)
}

// readAppConfigProfileInputs reads a configuration profile's description
// and retrieval role (unless the role is a reference).
func readAppConfigProfileInputs(p *Provider, ctx context.Context, id string, state, inputs map[string]any) (map[string]any, error) {
	out, err := p.appconfigClient.GetConfigurationProfile(ctx, &appconfig.GetConfigurationProfileInput{
		ApplicationId: aws.String(stateAttrs(state).get("application_id")), ConfigurationProfileId: aws.String(id),
	})
	if err != nil {
		if ok, ferr := found(err); !ok && ferr == nil {
			return nil, nil
		}
		return nil, err
	}
	live := map[string]any{"description": unlessDefault(aws.ToString(out.Description), "", inputs["description"])}
	if !hasReference(inputs["retrieval_role_arn"]) {
		live["retrieval_role_arn"] = unlessDefault(aws.ToString(out.RetrievalRoleArn), "", inputs["retrieval_role_arn"])
	}
	return live, nil
}
