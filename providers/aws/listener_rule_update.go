package aws

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	elb "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2"
	"github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2/types"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

func (c ListenerRuleConfig) actions() []types.Action {
	var actions []types.Action
	for _, a := range c.Actions {
		actions = append(actions, types.Action{
			Type:           types.ActionTypeEnum(a.Type),
			TargetGroupArn: aws.String(a.TargetGroupArn),
		})
	}
	return actions
}

func (c ListenerRuleConfig) conditions() []types.RuleCondition {
	var conditions []types.RuleCondition
	for _, c := range c.Conditions {
		cond := types.RuleCondition{Field: c.Field}
		if len(c.Values) > 0 {
			cond.Values = c.Values
		}
		if c.HostHeaderConfig != nil {
			cond.HostHeaderConfig = &types.HostHeaderConditionConfig{Values: c.HostHeaderConfig.Values}
		}
		if c.PathPatternConfig != nil {
			cond.PathPatternConfig = &types.PathPatternConditionConfig{Values: c.PathPatternConfig.Values}
		}
		conditions = append(conditions, cond)
	}
	return conditions
}

// updateListenerRule changes a rule's actions and conditions with ModifyRule
// and its priority with SetRulePriorities, keeping its ARN. ModifyRule always
// runs: recorded inputs keep target groups as unresolved references, so they
// can't be compared with the desired ARNs, and resending them is harmless.
func (p *Provider) updateListenerRule(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired ListenerRuleConfig
	var state ListenerRuleState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	if _, err := p.elbv2Client.ModifyRule(ctx, &elb.ModifyRuleInput{
		RuleArn:    aws.String(state.ARN),
		Actions:    desired.actions(),
		Conditions: desired.conditions(),
	}); err != nil {
		return nil, fmt.Errorf("failed to modify rule: %w", err)
	}
	if prior.Priority != desired.Priority {
		if _, err := p.elbv2Client.SetRulePriorities(ctx, &elb.SetRulePrioritiesInput{
			RulePriorities: []types.RulePriorityPair{{RuleArn: aws.String(state.ARN), Priority: aws.Int32(int32(desired.Priority))}},
		}); err != nil {
			return nil, fmt.Errorf("failed to set rule priority: %w", err)
		}
	}
	return unchanged(req)
}

// readListenerRuleInputs reads a rule's live priority, conditions and (when
// their target groups aren't references) actions. Conditions compare by
// field and values, whichever way the configuration spelled them.
func readListenerRuleInputs(p *Provider, ctx context.Context, arn string, _, inputs map[string]any) (map[string]any, error) {
	out, err := p.elbv2Client.DescribeRules(ctx, &elb.DescribeRulesInput{RuleArns: []string{arn}})
	if err != nil {
		if ok, ferr := found(err); !ok && ferr == nil {
			return nil, nil
		}
		return nil, err
	}
	if len(out.Rules) == 0 {
		return nil, nil
	}
	r := out.Rules[0]
	live := map[string]any{}
	if n, err := strconv.Atoi(aws.ToString(r.Priority)); err == nil {
		live["priority"] = n
	}
	var recorded ListenerRuleConfig
	if err := remarshal(inputs, &recorded); err != nil {
		return nil, err
	}
	if !hasReference(inputs["conditions"]) {
		liveConds := make([]string, 0, len(r.Conditions))
		var conds []any
		for _, c := range r.Conditions {
			values := conditionValues(c.Values, c.HostHeaderConfig, c.PathPatternConfig)
			liveConds = append(liveConds, conditionKey(aws.ToString(c.Field), values))
			conds = append(conds, map[string]any{"field": aws.ToString(c.Field), "values": values,
				"host_header_config": nil, "path_pattern_config": nil})
		}
		var recConds []string
		for _, c := range recorded.conditions() {
			recConds = append(recConds, conditionKey(aws.ToString(c.Field), conditionValues(c.Values, c.HostHeaderConfig, c.PathPatternConfig)))
		}
		slices.Sort(liveConds)
		slices.Sort(recConds)
		if slices.Equal(liveConds, recConds) {
			live["conditions"] = inputs["conditions"]
		} else {
			live["conditions"] = conds
		}
	}
	if !hasReference(inputs["actions"]) {
		var acts []any
		same := len(r.Actions) == len(recorded.Actions)
		for i, a := range r.Actions {
			act := map[string]any{"type": string(a.Type), "target_group_arn": aws.ToString(a.TargetGroupArn)}
			if same && (recorded.Actions[i].Type != string(a.Type) || recorded.Actions[i].TargetGroupArn != aws.ToString(a.TargetGroupArn)) {
				same = false
			}
			acts = append(acts, act)
		}
		if same {
			live["actions"] = inputs["actions"]
		} else {
			live["actions"] = acts
		}
	}
	return live, nil
}

// conditionValues gathers a condition's values from wherever it holds them.
func conditionValues(values []string, host *types.HostHeaderConditionConfig, path *types.PathPatternConditionConfig) []string {
	all := slices.Clone(values)
	if host != nil {
		all = append(all, host.Values...)
	}
	if path != nil {
		all = append(all, path.Values...)
	}
	slices.Sort(all)
	return slices.Compact(all)
}

func conditionKey(field string, values []string) string {
	return field + "=" + strings.Join(values, ",")
}
