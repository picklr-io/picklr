package aws

import (
	"context"
	"fmt"
	"sort"

	"github.com/aws/aws-sdk-go-v2/aws"
	elbv2 "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2"
	elbv2types "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2/types"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

// A record set's TTL, values and alias change with the same UPSERT that
// creates it, so its updater is applyRecordSet.

// readRecordSetInputs reads a record's live TTL and values. Alias records and
// values holding references aren't compared.
func readRecordSetInputs(p *Provider, ctx context.Context, id string, _, inputs map[string]any) (map[string]any, error) {
	_, rs, err := p.lookupRecordSet(ctx, id)
	if err != nil || rs == nil || inputs["alias"] != nil {
		return nil, err
	}
	live := map[string]any{"ttl": aws.ToInt64(rs.TTL)}
	if !hasReference(inputs["records"]) {
		var recorded []string
		if list, ok := inputs["records"].([]any); ok {
			for _, v := range list {
				recorded = append(recorded, fmt.Sprint(v))
			}
		}
		var values []string
		for _, r := range rs.ResourceRecords {
			values = append(values, aws.ToString(r.Value))
		}
		if !sameStrings(recorded, values) {
			live["records"] = values
		}
	}
	return live, nil
}

// sameStrings reports whether a and b hold the same values in any order.
func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	a, b = append([]string(nil), a...), append([]string(nil), b...)
	sort.Strings(a)
	sort.Strings(b)
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func listenerActions(actions []Action) []elbv2types.Action {
	out := make([]elbv2types.Action, 0, len(actions))
	for _, a := range actions {
		out = append(out, elbv2types.Action{
			Type:           elbv2types.ActionTypeEnum(a.Type),
			TargetGroupArn: aws.String(a.TargetGroupArn),
		})
	}
	return out
}

// updateListener changes a listener's port, protocol and default actions.
func (p *Provider) updateListener(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired ListenerConfig
	var state ListenerState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	_, err := p.elbv2Client.ModifyListener(ctx, &elbv2.ModifyListenerInput{
		ListenerArn:    &state.ARN,
		Port:           aws.Int32(int32(desired.Port)),
		Protocol:       elbv2types.ProtocolEnum(desired.Protocol),
		DefaultActions: listenerActions(desired.DefaultActions),
	})
	if err != nil {
		return nil, fmt.Errorf("failed to modify listener: %w", err)
	}
	return unchanged(req)
}

func readListenerInputs(p *Provider, ctx context.Context, arn string, _, inputs map[string]any) (map[string]any, error) {
	out, err := p.elbv2Client.DescribeListeners(ctx, &elbv2.DescribeListenersInput{ListenerArns: []string{arn}})
	if err != nil {
		return nil, err
	}
	if len(out.Listeners) == 0 {
		return nil, nil
	}
	l := out.Listeners[0]
	live := map[string]any{"port": aws.ToInt32(l.Port), "protocol": string(l.Protocol)}
	if !hasReference(inputs["default_actions"]) {
		actions := []any{}
		for _, a := range l.DefaultActions {
			actions = append(actions, map[string]any{"type": string(a.Type), "target_group_arn": aws.ToString(a.TargetGroupArn)})
		}
		live["default_actions"] = actions
	}
	return live, nil
}

// updateTargetGroup changes a target group's health check settings.
func (p *Provider) updateTargetGroup(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired TargetGroupConfig
	var state TargetGroupState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	h := desired.targetGroupHealth
	input := &elbv2.ModifyTargetGroupInput{
		TargetGroupArn:             &state.ARN,
		HealthCheckPath:            h.HealthCheckPath,
		HealthCheckPort:            h.HealthCheckPort,
		HealthCheckIntervalSeconds: h.HealthCheckInterval,
		HealthCheckTimeoutSeconds:  h.HealthCheckTimeout,
		HealthyThresholdCount:      h.HealthyThreshold,
		UnhealthyThresholdCount:    h.UnhealthyThreshold,
	}
	if h.HealthCheckProtocol != nil {
		input.HealthCheckProtocol = elbv2types.ProtocolEnum(*h.HealthCheckProtocol)
	}
	if h.Matcher != nil {
		input.Matcher = &elbv2types.Matcher{HttpCode: h.Matcher}
	}
	if _, err := p.elbv2Client.ModifyTargetGroup(ctx, input); err != nil {
		return nil, fmt.Errorf("failed to modify target group: %w", err)
	}
	return unchanged(req)
}

// readTargetGroupInputs reads the health check settings the configuration sets.
func readTargetGroupInputs(p *Provider, ctx context.Context, arn string, _, inputs map[string]any) (map[string]any, error) {
	out, err := p.elbv2Client.DescribeTargetGroups(ctx, &elbv2.DescribeTargetGroupsInput{TargetGroupArns: []string{arn}})
	if err != nil {
		return nil, err
	}
	if len(out.TargetGroups) == 0 {
		return nil, nil
	}
	tg := out.TargetGroups[0]
	values := map[string]any{
		"health_check_path":             aws.ToString(tg.HealthCheckPath),
		"health_check_protocol":         string(tg.HealthCheckProtocol),
		"health_check_port":             aws.ToString(tg.HealthCheckPort),
		"health_check_interval_seconds": aws.ToInt32(tg.HealthCheckIntervalSeconds),
		"health_check_timeout_seconds":  aws.ToInt32(tg.HealthCheckTimeoutSeconds),
		"healthy_threshold_count":       aws.ToInt32(tg.HealthyThresholdCount),
		"unhealthy_threshold_count":     aws.ToInt32(tg.UnhealthyThresholdCount),
	}
	if tg.Matcher != nil {
		values["matcher"] = aws.ToString(tg.Matcher.HttpCode)
	}
	live := map[string]any{}
	for k, v := range values {
		if inputs[k] != nil {
			live[k] = v
		}
	}
	return live, nil
}

var targetGroupHealthAttrs = []string{
	"health_check_path", "health_check_protocol", "health_check_port", "health_check_interval_seconds",
	"health_check_timeout_seconds", "healthy_threshold_count", "unhealthy_threshold_count", "matcher",
}
