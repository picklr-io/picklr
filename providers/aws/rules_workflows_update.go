package aws

import (
	"context"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/eventbridge"
	"github.com/aws/aws-sdk-go-v2/service/sfn"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

// An EventBridge rule's settings change with the same PutRule that creates
// it, which keeps the rule's targets, so its updater is applyRule.

// readRuleInputs reads a rule's live schedule, pattern, description and
// state.
func readRuleInputs(p *Provider, ctx context.Context, name string, state, inputs map[string]any) (map[string]any, error) {
	arn, _ := state["arn"].(string)
	out, err := p.eventbridgeClient.DescribeRule(ctx, &eventbridge.DescribeRuleInput{Name: &name, EventBusName: ruleBus(arn)})
	if err != nil {
		if ok, ferr := found(err); !ok && ferr == nil {
			return nil, nil
		}
		return nil, err
	}
	live := map[string]any{"State": string(out.State)}
	if inputs["ScheduleExpression"] != nil {
		live["ScheduleExpression"] = aws.ToString(out.ScheduleExpression)
	}
	if recorded, ok := inputs["EventPattern"].(string); ok && !hasReference(recorded) {
		if doc := aws.ToString(out.EventPattern); !sameJSON(recorded, doc) {
			live["EventPattern"] = doc
		}
	}
	if inputs["Description"] != nil {
		live["Description"] = aws.ToString(out.Description)
	}
	return live, nil
}

// updateStateMachine changes a state machine's definition and role, keeping
// its ARN and execution history. Its tags change through its tagger (see
// withTags).
func (p *Provider) updateStateMachine(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired StateMachineConfig
	var state StateMachineState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	input := &sfn.UpdateStateMachineInput{StateMachineArn: &state.ARN}
	if desired.Definition != prior.Definition {
		input.Definition = &desired.Definition
	}
	if desired.RoleArn != prior.RoleArn {
		input.RoleArn = &desired.RoleArn
	}
	if _, err := p.sfnClient.UpdateStateMachine(ctx, input); err != nil {
		return nil, fmt.Errorf("failed to update state machine: %w", err)
	}
	return unchanged(req)
}

// readStateMachineInputs reads a state machine's live definition and role.
func readStateMachineInputs(p *Provider, ctx context.Context, arn string, _, inputs map[string]any) (map[string]any, error) {
	out, err := p.sfnClient.DescribeStateMachine(ctx, &sfn.DescribeStateMachineInput{StateMachineArn: &arn})
	if err != nil {
		if ok, ferr := found(err); !ok && ferr == nil {
			return nil, nil
		}
		return nil, err
	}
	live := map[string]any{}
	if recorded, ok := inputs["definition"].(string); ok && !hasReference(recorded) {
		if doc := aws.ToString(out.Definition); !sameJSON(recorded, doc) {
			live["definition"] = doc
		}
	}
	if !hasReference(inputs["role_arn"]) {
		live["role_arn"] = aws.ToString(out.RoleArn)
	}
	return live, nil
}
