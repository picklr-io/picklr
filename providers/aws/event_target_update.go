package aws

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/eventbridge"
)

// targetIDs returns the IDs of a target resource's targets.
func (c TargetConfig) targetIDs() []string {
	ids := make([]string, len(c.Targets))
	for i, t := range c.Targets {
		ids[i] = t.Id
	}
	return ids
}

// eventTargetIDChanges forces a replacement when a target's ID changes: the
// ID names the target on the rule, so the old one must be removed. An ARN or
// input change keeps the ID, and PutTargets (the updater, as on create)
// replaces the target in place.
func eventTargetIDChanges(prior, desired []byte) []string {
	var a, b TargetConfig
	if json.Unmarshal(prior, &a) != nil || json.Unmarshal(desired, &b) != nil {
		return nil
	}
	if !slices.Equal(a.targetIDs(), b.targetIDs()) {
		return []string{"Targets"}
	}
	return nil
}

// readEventTargetInputs reads the live ARN and input of a rule's targets,
// in the shape the configuration records them. Targets whose ARN is a
// reference aren't compared.
func readEventTargetInputs(p *Provider, ctx context.Context, rule string, state, inputs map[string]any) (map[string]any, error) {
	if hasReference(inputs["Targets"]) {
		return nil, nil
	}
	var recorded TargetConfig
	if err := remarshal(inputs, &recorded); err != nil {
		return nil, err
	}
	in := &eventbridge.ListTargetsByRuleInput{Rule: aws.String(rule)}
	if bus, _ := state["event_bus_name"].(string); bus != "" {
		in.EventBusName = &bus
	}
	live := map[string]map[string]any{}
	for {
		out, err := p.eventbridgeClient.ListTargetsByRule(ctx, in)
		if err != nil {
			if ok, ferr := found(err); !ok && ferr == nil {
				return nil, nil
			}
			return nil, err
		}
		for _, t := range out.Targets {
			var input any
			if t.Input != nil {
				input = *t.Input
			}
			live[aws.ToString(t.Id)] = map[string]any{"Id": aws.ToString(t.Id), "Arn": aws.ToString(t.Arn), "Input": input}
		}
		if out.NextToken == nil {
			break
		}
		in.NextToken = out.NextToken
	}
	targets := make([]any, 0, len(recorded.Targets))
	for _, t := range recorded.Targets {
		if l, ok := live[t.Id]; ok {
			if t.Input != nil && l["Input"] != nil && sameJSON(*t.Input, l["Input"].(string)) {
				l["Input"] = *t.Input
			}
			targets = append(targets, l)
		}
	}
	return map[string]any{"Targets": targets}, nil
}
