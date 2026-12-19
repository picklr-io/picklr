package aws

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/service/glue"
	"github.com/aws/aws-sdk-go-v2/service/glue/types"
	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

type CatalogDatabaseConfig struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	LocationUri string `json:"location_uri"`
}

type CatalogDatabaseState struct {
	Name string `json:"name"`
}

func (p *Provider) applyCatalogDatabase(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	if req.DesiredConfigJson == nil {
		var prior CatalogDatabaseState
		if err := json.Unmarshal(req.PriorStateJson, &prior); err != nil {
			return nil, fmt.Errorf("failed to unmarshal prior: %w", err)
		}
		if prior.Name != "" {
			_, err := p.glueClient.DeleteDatabase(ctx, &glue.DeleteDatabaseInput{
				Name: &prior.Name,
			})
			if err != nil {
				return nil, fmt.Errorf("failed to delete database: %w", err)
			}
		}
		return &pb.ApplyResponse{}, nil
	}

	var desired CatalogDatabaseConfig
	if err := decodeDesired(req.DesiredConfigJson, &desired); err != nil {
		return nil, fmt.Errorf("failed to unmarshal desired: %w", err)
	}

	input := &types.DatabaseInput{
		Name: &desired.Name,
	}
	if desired.Description != "" {
		input.Description = &desired.Description
	}
	if desired.LocationUri != "" {
		input.LocationUri = &desired.LocationUri
	}

	_, err := p.glueClient.CreateDatabase(ctx, &glue.CreateDatabaseInput{
		DatabaseInput: input,
	})
	if err != nil {
		// handle existing
	}

	newState := CatalogDatabaseState{Name: desired.Name}
	stateJSON, _ := json.Marshal(newState)
	return &pb.ApplyResponse{NewStateJson: stateJSON}, nil
}

type CrawlerConfig struct {
	Name         string                 `json:"name"`
	DatabaseName string                 `json:"database_name"`
	Role         string                 `json:"role"`
	Targets      map[string]interface{} `json:"targets"`
	Tags         map[string]string      `json:"tags"`
}

type CrawlerState struct {
	Name string `json:"name"`
}

func (p *Provider) applyCrawler(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	if req.DesiredConfigJson == nil {
		var prior CrawlerState
		if err := json.Unmarshal(req.PriorStateJson, &prior); err != nil {
			return nil, fmt.Errorf("failed to unmarshal prior: %w", err)
		}
		if prior.Name != "" {
			_, err := p.glueClient.DeleteCrawler(ctx, &glue.DeleteCrawlerInput{
				Name: &prior.Name,
			})
			if err != nil {
				return nil, fmt.Errorf("failed to delete crawler: %w", err)
			}
		}
		return &pb.ApplyResponse{}, nil
	}

	var desired CrawlerConfig
	if err := decodeDesired(req.DesiredConfigJson, &desired); err != nil {
		return nil, fmt.Errorf("failed to unmarshal desired: %w", err)
	}

	targets := &types.CrawlerTargets{}
	// Simplified parsing map[string]interface
	if s3Targets, ok := desired.Targets["S3Targets"].([]interface{}); ok {
		for _, t := range s3Targets {
			if path, ok := t.(string); ok {
				targets.S3Targets = append(targets.S3Targets, types.S3Target{Path: &path})
			}
		}
	}

	_, err := p.glueClient.CreateCrawler(ctx, &glue.CreateCrawlerInput{
		Name:         &desired.Name,
		Role:         &desired.Role,
		DatabaseName: &desired.DatabaseName,
		Targets:      targets,
		Tags:         desired.Tags,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to create crawler: %w", err)
	}

	newState := CrawlerState{Name: desired.Name}
	stateJSON, _ := json.Marshal(newState)
	return &pb.ApplyResponse{NewStateJson: stateJSON}, nil
}

// Jobs and Triggers skipped for brevity/complexity in this iteration,
// focusing on verifying schemas and basic resources.
// Adding placeholders.

type JobConfig struct {
	Name string `json:"name"`
	Role string `json:"role"`
	// Command uses the API's field names: name ("glueetl", "pythonshell"),
	// scriptLocation, pythonVersion.
	Command map[string]string `json:"command"`
	Tags    map[string]string `json:"tags"`
}

type JobState struct {
	Name string `json:"name"`
}

func (p *Provider) applyJob(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	if req.DesiredConfigJson == nil {
		var prior JobState
		if err := json.Unmarshal(req.PriorStateJson, &prior); err != nil {
			return nil, fmt.Errorf("failed to unmarshal prior state: %w", err)
		}
		if prior.Name != "" {
			// DeleteJob succeeds when the job is already gone.
			if _, err := p.glueClient.DeleteJob(ctx, &glue.DeleteJobInput{JobName: &prior.Name}); err != nil {
				return nil, fmt.Errorf("failed to delete job: %w", err)
			}
		}
		return &pb.ApplyResponse{}, nil
	}

	var desired JobConfig
	if err := decodeDesired(req.DesiredConfigJson, &desired); err != nil {
		return nil, fmt.Errorf("failed to unmarshal desired: %w", err)
	}
	var command types.JobCommand
	if err := remarshal(desired.Command, &command); err != nil {
		return nil, fmt.Errorf("invalid command: %w", err)
	}
	if _, err := p.glueClient.CreateJob(ctx, &glue.CreateJobInput{
		Name:    &desired.Name,
		Role:    &desired.Role,
		Command: &command,
		Tags:    desired.Tags,
	}); err != nil {
		return nil, fmt.Errorf("failed to create job: %w", err)
	}
	stateJSON, _ := json.Marshal(JobState{Name: desired.Name})
	return &pb.ApplyResponse{NewStateJson: stateJSON}, nil
}

type TriggerConfig struct {
	Name string `json:"name"`
	Type string `json:"type"`
	// Actions use the API's field names, e.g. jobName, arguments.
	Actions []map[string]any  `json:"actions"`
	Tags    map[string]string `json:"tags"`
}

type GlueTriggerState struct {
	Name string `json:"name"`
}

func (p *Provider) applyTrigger(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	if req.DesiredConfigJson == nil {
		var prior GlueTriggerState
		if err := json.Unmarshal(req.PriorStateJson, &prior); err != nil {
			return nil, fmt.Errorf("failed to unmarshal prior state: %w", err)
		}
		if prior.Name != "" {
			_, err := p.glueClient.DeleteTrigger(ctx, &glue.DeleteTriggerInput{Name: &prior.Name})
			var nf *types.EntityNotFoundException
			if err != nil && !errors.As(err, &nf) {
				return nil, fmt.Errorf("failed to delete trigger: %w", err)
			}
		}
		return &pb.ApplyResponse{}, nil
	}

	var desired TriggerConfig
	if err := decodeDesired(req.DesiredConfigJson, &desired); err != nil {
		return nil, fmt.Errorf("failed to unmarshal desired: %w", err)
	}
	var actions []types.Action
	if err := remarshal(desired.Actions, &actions); err != nil {
		return nil, fmt.Errorf("invalid actions: %w", err)
	}
	if _, err := p.glueClient.CreateTrigger(ctx, &glue.CreateTriggerInput{
		Name:    &desired.Name,
		Type:    types.TriggerType(desired.Type),
		Actions: actions,
		Tags:    desired.Tags,
	}); err != nil {
		return nil, fmt.Errorf("failed to create trigger: %w", err)
	}
	stateJSON, _ := json.Marshal(GlueTriggerState{Name: desired.Name})
	return &pb.ApplyResponse{NewStateJson: stateJSON}, nil
}
