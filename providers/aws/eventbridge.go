package aws

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/service/eventbridge"
	"github.com/aws/aws-sdk-go-v2/service/eventbridge/types"
	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

type EventBusConfig struct {
	Name string `json:"name"`
}

type EventBusState struct {
	Name string `json:"name"`
	ARN  string `json:"arn"`
}

func (p *Provider) applyEventBus(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	if req.DesiredConfigJson == nil {
		var prior EventBusState
		if err := json.Unmarshal(req.PriorStateJson, &prior); err != nil {
			return nil, fmt.Errorf("failed to unmarshal prior: %w", err)
		}
		if prior.Name != "" {
			_, err := p.eventbridgeClient.DeleteEventBus(ctx, &eventbridge.DeleteEventBusInput{
				Name: &prior.Name,
			})
			if err != nil {
				return nil, fmt.Errorf("failed to delete event bus: %w", err)
			}
		}
		return &pb.ApplyResponse{}, nil
	}

	var desired EventBusConfig
	if err := decodeDesired(req.DesiredConfigJson, &desired); err != nil {
		return nil, fmt.Errorf("failed to unmarshal desired: %w", err)
	}

	resp, err := p.eventbridgeClient.CreateEventBus(ctx, &eventbridge.CreateEventBusInput{
		Name: &desired.Name,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to create event bus: %w", err)
	}

	arn := ""
	if resp != nil {
		arn = *resp.EventBusArn
	}

	newState := EventBusState{Name: desired.Name, ARN: arn}
	stateJSON, _ := json.Marshal(newState)
	return &pb.ApplyResponse{NewStateJson: stateJSON}, nil
}

type RuleConfig struct {
	Name               string  `json:"Name"`
	EventBusName       *string `json:"EventBusName"`
	EventPattern       *string `json:"EventPattern"`
	ScheduleExpression *string `json:"ScheduleExpression"`
	Description        *string `json:"Description"`
	State              *string `json:"State"`
}

type RuleState struct {
	Name string `json:"name"`
	ARN  string `json:"arn"`
}

func (p *Provider) applyRule(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	if req.DesiredConfigJson == nil {
		var prior RuleState
		if err := json.Unmarshal(req.PriorStateJson, &prior); err != nil {
			return nil, fmt.Errorf("failed to unmarshal prior: %w", err)
		}
		if prior.Name != "" {
			_, err := p.eventbridgeClient.DeleteRule(ctx, &eventbridge.DeleteRuleInput{
				Name: &prior.Name,
			})
			if err != nil {
				return nil, fmt.Errorf("failed to delete rule: %w", err)
			}
		}
		return &pb.ApplyResponse{}, nil
	}

	var desired RuleConfig
	if err := decodeDesired(req.DesiredConfigJson, &desired); err != nil {
		return nil, fmt.Errorf("failed to unmarshal desired: %w", err)
	}

	input := &eventbridge.PutRuleInput{
		Name: &desired.Name,
	}
	if desired.EventBusName != nil {
		input.EventBusName = desired.EventBusName
	}
	if desired.EventPattern != nil {
		input.EventPattern = desired.EventPattern
	}
	if desired.ScheduleExpression != nil {
		input.ScheduleExpression = desired.ScheduleExpression
	}
	input.Description = desired.Description
	if desired.State != nil {
		input.State = types.RuleState(*desired.State)
	}

	resp, err := p.eventbridgeClient.PutRule(ctx, input)
	if err != nil {
		return nil, fmt.Errorf("failed to put rule: %w", err)
	}

	newState := RuleState{Name: desired.Name, ARN: *resp.RuleArn}
	stateJSON, _ := json.Marshal(newState)
	return &pb.ApplyResponse{NewStateJson: stateJSON}, nil
}

type TargetConfig struct {
	Rule         string  `json:"Rule"`
	EventBusName *string `json:"EventBusName"`
	Targets      []struct {
		Id    string  `json:"Id"`
		Arn   string  `json:"Arn"`
		Input *string `json:"Input"`
	} `json:"Targets"`
}

type TargetState struct {
	Rule         string   `json:"rule"`
	EventBusName string   `json:"event_bus_name,omitempty"`
	Ids          []string `json:"ids"`
}

func (p *Provider) applyTarget(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	if req.DesiredConfigJson == nil {
		var prior TargetState
		if err := json.Unmarshal(req.PriorStateJson, &prior); err != nil {
			return nil, fmt.Errorf("failed to unmarshal prior state: %w", err)
		}
		if prior.Rule == "" || len(prior.Ids) == 0 {
			return &pb.ApplyResponse{}, nil
		}
		input := &eventbridge.RemoveTargetsInput{Rule: &prior.Rule, Ids: prior.Ids}
		if prior.EventBusName != "" {
			input.EventBusName = &prior.EventBusName
		}
		if _, err := p.eventbridgeClient.RemoveTargets(ctx, input); err != nil {
			var nf *types.ResourceNotFoundException
			if !errors.As(err, &nf) {
				return nil, fmt.Errorf("failed to remove targets: %w", err)
			}
		}
		return &pb.ApplyResponse{}, nil
	}

	var desired TargetConfig
	if err := decodeDesired(req.DesiredConfigJson, &desired); err != nil {
		return nil, fmt.Errorf("failed to unmarshal desired: %w", err)
	}

	var targets []types.Target
	var ids []string
	for _, t := range desired.Targets {
		targets = append(targets, types.Target{
			Id:    func(s string) *string { return &s }(t.Id),
			Arn:   func(s string) *string { return &s }(t.Arn),
			Input: t.Input,
		})
		ids = append(ids, t.Id)
	}

	_, err := p.eventbridgeClient.PutTargets(ctx, &eventbridge.PutTargetsInput{
		Rule:         &desired.Rule,
		EventBusName: desired.EventBusName,
		Targets:      targets,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to put targets: %w", err)
	}

	newState := TargetState{Rule: desired.Rule, Ids: ids}
	if desired.EventBusName != nil {
		newState.EventBusName = *desired.EventBusName
	}
	stateJSON, _ := json.Marshal(newState)
	return &pb.ApplyResponse{NewStateJson: stateJSON}, nil
}
