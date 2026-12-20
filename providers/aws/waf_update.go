package aws

import (
	"context"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/wafv2"
	"github.com/aws/aws-sdk-go-v2/service/wafv2/types"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

// updateWebACL changes a web ACL's description, default action, rules and
// visibility settings with UpdateWebACL, which replaces all of them, so it
// sends the whole desired configuration. WAF rejects an update without the
// current lock token, so it reads that first. Tags change through the web
// ACL's tagger (see withTags).
func (p *Provider) updateWebACL(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired WebACLConfig
	var state WebACLState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	scope := wafScopeOf(desired.Scope)
	live, err := p.wafv2Client.GetWebACL(ctx, &wafv2.GetWebACLInput{Id: &state.Id, Name: &state.Name, Scope: scope})
	if err != nil {
		return nil, fmt.Errorf("failed to read web ACL: %w", err)
	}
	metricName := desired.metricName()
	out, err := p.wafv2Client.UpdateWebACL(ctx, &wafv2.UpdateWebACLInput{
		Id:            &state.Id,
		Name:          &state.Name,
		Scope:         scope,
		LockToken:     live.LockToken,
		Description:   optional(desired.Description),
		DefaultAction: desired.defaultAction(),
		Rules:         desired.rules(),
		VisibilityConfig: &types.VisibilityConfig{
			CloudWatchMetricsEnabled: desired.CloudWatchMetricsEnabled,
			MetricName:               &metricName,
			SampledRequestsEnabled:   desired.SampledRequestsEnabled,
		},
	})
	if err != nil {
		return nil, fmt.Errorf("failed to update web ACL: %w", err)
	}
	state.LockToken = aws.ToString(out.NextLockToken)
	return marshalNewState(state)
}

// readWebACLInputs reads a web ACL's live description, default action, rules
// and visibility settings. Unset settings that hold their default stay unset.
func readWebACLInputs(p *Provider, ctx context.Context, id string, state, inputs map[string]any) (map[string]any, error) {
	s := stateAttrs(state)
	out, err := p.wafv2Client.GetWebACL(ctx, &wafv2.GetWebACLInput{Id: aws.String(id), Name: aws.String(s.get("name")), Scope: wafScope(s.get("arn"))})
	if err != nil {
		if ok, ferr := found(err); !ok && ferr == nil {
			return nil, nil
		}
		return nil, err
	}
	acl := out.WebACL
	if acl == nil {
		return nil, nil
	}
	defaultAction := "allow"
	if acl.DefaultAction != nil && acl.DefaultAction.Block != nil {
		defaultAction = "block"
	}
	live := map[string]any{
		"description":    unlessDefault(aws.ToString(acl.Description), "", inputs["description"]),
		"default_action": defaultAction,
	}
	if vc := acl.VisibilityConfig; vc != nil {
		live["cloud_watch_metrics_enabled"] = vc.CloudWatchMetricsEnabled
		live["sampled_requests_enabled"] = vc.SampledRequestsEnabled
		name, _ := inputs["web_acl_name"].(string)
		live["metric_name"] = unlessDefault(aws.ToString(vc.MetricName), name, inputs["metric_name"])
	}
	if !hasReference(inputs["rules"]) {
		live["rules"] = liveWebACLRules(acl.Rules, inputs["rules"])
	}
	return live, nil
}

// liveWebACLRules returns a web ACL's rules in the shape the configuration
// records them, keeping unset fields unset where the live value is their
// default (vendor AWS, action allow; a managed rule group has no action).
func liveWebACLRules(rules []types.Rule, recorded any) any {
	if len(rules) == 0 && recorded == nil {
		return nil
	}
	byName := map[string]map[string]any{}
	if list, ok := recorded.([]any); ok {
		for _, r := range list {
			if m, ok := r.(map[string]any); ok {
				if name, ok := m["name"].(string); ok {
					byName[name] = m
				}
			}
		}
	}
	out := make([]any, 0, len(rules))
	for _, r := range rules {
		name := aws.ToString(r.Name)
		rec := byName[name]
		rule := map[string]any{
			"name":                      name,
			"priority":                  r.Priority,
			"action":                    rec["action"],
			"managed_rule_group_name":   nil,
			"managed_rule_group_vendor": nil,
		}
		if r.Statement != nil && r.Statement.ManagedRuleGroupStatement != nil {
			mg := r.Statement.ManagedRuleGroupStatement
			rule["managed_rule_group_name"] = aws.ToString(mg.Name)
			rule["managed_rule_group_vendor"] = unlessDefault(aws.ToString(mg.VendorName), "AWS", rec["managed_rule_group_vendor"])
		} else {
			action := "allow"
			if r.Action != nil && r.Action.Block != nil {
				action = "block"
			} else if r.Action != nil && r.Action.Count != nil {
				action = "count"
			}
			rule["action"] = unlessDefault(action, "allow", rec["action"])
		}
		out = append(out, rule)
	}
	return out
}

// unlessDefault returns live, or nil when the configuration left the setting
// unset (recorded is nil) and live is its default.
func unlessDefault(live, def string, recorded any) any {
	if recorded == nil && live == def {
		return nil
	}
	return live
}

// optional returns a pointer to s, or nil when s is empty.
func optional(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// updateIPSet changes an IP set's addresses and description with UpdateIPSet,
// which replaces both, after reading the current lock token. Rules that use
// the set see the new addresses at once. Tags change through its tagger.
func (p *Provider) updateIPSet(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired IPSetConfig
	var state IPSetState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	scope := wafScopeOf(desired.Scope)
	live, err := p.wafv2Client.GetIPSet(ctx, &wafv2.GetIPSetInput{Id: &state.Id, Name: &state.Name, Scope: scope})
	if err != nil {
		return nil, fmt.Errorf("failed to read IP set: %w", err)
	}
	addresses := desired.Addresses
	if addresses == nil {
		addresses = []string{}
	}
	out, err := p.wafv2Client.UpdateIPSet(ctx, &wafv2.UpdateIPSetInput{
		Id:          &state.Id,
		Name:        &state.Name,
		Scope:       scope,
		LockToken:   live.LockToken,
		Addresses:   addresses,
		Description: optional(desired.Description),
	})
	if err != nil {
		return nil, fmt.Errorf("failed to update IP set: %w", err)
	}
	state.LockToken = aws.ToString(out.NextLockToken)
	return marshalNewState(state)
}

// readIPSetInputs reads an IP set's live addresses (compared as a set, in the
// configured order) and description.
func readIPSetInputs(p *Provider, ctx context.Context, id string, state, inputs map[string]any) (map[string]any, error) {
	s := stateAttrs(state)
	out, err := p.wafv2Client.GetIPSet(ctx, &wafv2.GetIPSetInput{Id: aws.String(id), Name: aws.String(s.get("name")), Scope: wafScope(s.get("arn"))})
	if err != nil {
		if ok, ferr := found(err); !ok && ferr == nil {
			return nil, nil
		}
		return nil, err
	}
	if out.IPSet == nil {
		return nil, nil
	}
	live := map[string]any{
		"description": unlessDefault(aws.ToString(out.IPSet.Description), "", inputs["description"]),
	}
	if !hasReference(inputs["addresses"]) {
		live["addresses"] = liveList(out.IPSet.Addresses, inputs["addresses"])
	}
	return live, nil
}

// metricName returns the rule group's CloudWatch metric name, which
// defaults to its name.
func (c WAFRuleGroupConfig) metricName() string {
	if c.MetricName != "" {
		return c.MetricName
	}
	return c.RuleGroupName
}

// updateRuleGroup changes a rule group's description and visibility settings
// with UpdateRuleGroup after reading the current lock token. UpdateRuleGroup
// replaces the rules too, so it sends the live ones back unchanged. Tags
// change through its tagger.
func (p *Provider) updateRuleGroup(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired WAFRuleGroupConfig
	var state WAFRuleGroupState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	scope := wafScopeOf(desired.Scope)
	live, err := p.wafv2Client.GetRuleGroup(ctx, &wafv2.GetRuleGroupInput{Id: &state.Id, Name: &state.Name, Scope: scope})
	if err != nil {
		return nil, fmt.Errorf("failed to read rule group: %w", err)
	}
	var rules []types.Rule
	if live.RuleGroup != nil {
		rules = live.RuleGroup.Rules
	}
	out, err := p.wafv2Client.UpdateRuleGroup(ctx, &wafv2.UpdateRuleGroupInput{
		Id:          &state.Id,
		Name:        &state.Name,
		Scope:       scope,
		LockToken:   live.LockToken,
		Description: optional(desired.Description),
		Rules:       rules,
		VisibilityConfig: &types.VisibilityConfig{
			CloudWatchMetricsEnabled: desired.CloudWatchMetricsEnabled,
			MetricName:               aws.String(desired.metricName()),
			SampledRequestsEnabled:   desired.SampledRequestsEnabled,
		},
	})
	if err != nil {
		return nil, fmt.Errorf("failed to update rule group: %w", err)
	}
	state.LockToken = aws.ToString(out.NextLockToken)
	return marshalNewState(state)
}

// readRuleGroupInputs reads a rule group's description and visibility
// settings.
func readRuleGroupInputs(p *Provider, ctx context.Context, id string, state, inputs map[string]any) (map[string]any, error) {
	s := stateAttrs(state)
	out, err := p.wafv2Client.GetRuleGroup(ctx, &wafv2.GetRuleGroupInput{Id: aws.String(id), Name: aws.String(s.get("name")), Scope: wafScope(s.get("arn"))})
	if err != nil {
		if ok, ferr := found(err); !ok && ferr == nil {
			return nil, nil
		}
		return nil, err
	}
	if out.RuleGroup == nil {
		return nil, nil
	}
	g := out.RuleGroup
	live := map[string]any{
		"description": unlessDefault(aws.ToString(g.Description), "", inputs["description"]),
	}
	if v := g.VisibilityConfig; v != nil {
		live["cloud_watch_metrics_enabled"] = v.CloudWatchMetricsEnabled
		live["sampled_requests_enabled"] = v.SampledRequestsEnabled
		live["metric_name"] = unlessDefault(aws.ToString(v.MetricName), aws.ToString(g.Name), inputs["metric_name"])
	}
	return live, nil
}
