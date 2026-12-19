package aws

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatch"
	cloudwatchtypes "github.com/aws/aws-sdk-go-v2/service/cloudwatch/types"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

// PutMetricAlarm and PutDashboard replace the whole definition, so every
// attribute but the name changes in place.
func init() {
	inPlaceUpdaters["aws:CloudWatch.Alarm"] = inPlaceUpdater{
		attrs: attrSet("metric_name", "namespace", "threshold", "comparison_operator", "evaluation_periods",
			"period", "statistic", "alarm_description", "dimensions", "alarm_actions", "ok_actions",
			"treat_missing_data", "tags"),
		update: (*Provider).updateAlarm,
	}
	inputReaders["aws:CloudWatch.Alarm"] = readAlarmInputs
	inPlaceUpdaters["aws:CloudWatch.Dashboard"] = inPlaceUpdater{
		attrs:  attrSet("dashboard_body"),
		update: (*Provider).updateDashboard,
	}
	inputReaders["aws:CloudWatch.Dashboard"] = readDashboardInputs
}

func (p *Provider) updateAlarm(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired AlarmConfig
	var state AlarmState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	// Tags given to PutMetricAlarm only apply when it creates the alarm.
	if err := p.putAlarm(ctx, desired); err != nil {
		return nil, err
	}
	set, remove := tagChanges(prior.Tags, desired.Tags)
	stateChanged := false
	if len(set) > 0 || len(remove) > 0 {
		if state.ARN == "" || strings.Contains(state.ARN, ":*:") {
			// Older state recorded a placeholder ARN.
			arn, err := p.alarmARN(ctx, state.AlarmName)
			if err != nil {
				return nil, err
			}
			state.ARN, stateChanged = arn, true
		}
		if len(set) > 0 {
			if _, err := p.cloudwatchClient.TagResource(ctx, &cloudwatch.TagResourceInput{ResourceARN: &state.ARN,
				Tags: tagList(set, func(k, v string) cloudwatchtypes.Tag {
					return cloudwatchtypes.Tag{Key: aws.String(k), Value: aws.String(v)}
				})}); err != nil {
				return nil, fmt.Errorf("failed to tag alarm: %w", err)
			}
		}
		if len(remove) > 0 {
			if _, err := p.cloudwatchClient.UntagResource(ctx, &cloudwatch.UntagResourceInput{ResourceARN: &state.ARN, TagKeys: remove}); err != nil {
				return nil, fmt.Errorf("failed to untag alarm: %w", err)
			}
		}
	}
	if stateChanged {
		stateJSON, err := json.Marshal(state)
		if err != nil {
			return nil, err
		}
		return &pb.ApplyResponse{NewStateJson: stateJSON}, nil
	}
	return unchanged(req)
}

func readAlarmInputs(p *Provider, ctx context.Context, name string, _, inputs map[string]any) (map[string]any, error) {
	a, err := p.describeAlarm(ctx, name)
	if err != nil || a == nil {
		return nil, err
	}
	live := map[string]any{
		"metric_name":         aws.ToString(a.MetricName),
		"namespace":           aws.ToString(a.Namespace),
		"threshold":           aws.ToFloat64(a.Threshold),
		"comparison_operator": string(a.ComparisonOperator),
		"evaluation_periods":  aws.ToInt32(a.EvaluationPeriods),
		"period":              aws.ToInt32(a.Period),
		"statistic":           string(a.Statistic),
	}
	// Optional settings are compared only when configured.
	if inputs["alarm_description"] != nil {
		live["alarm_description"] = aws.ToString(a.AlarmDescription)
	}
	if inputs["treat_missing_data"] != nil {
		live["treat_missing_data"] = aws.ToString(a.TreatMissingData)
	}
	// Recorded inputs keep references unresolved; compare resolved lists only.
	if inputs["alarm_actions"] != nil && !hasReference(inputs["alarm_actions"]) {
		live["alarm_actions"] = anyList(a.AlarmActions)
	}
	if inputs["ok_actions"] != nil && !hasReference(inputs["ok_actions"]) {
		live["ok_actions"] = anyList(a.OKActions)
	}
	if inputs["dimensions"] != nil {
		dims := map[string]any{}
		for _, d := range a.Dimensions {
			dims[aws.ToString(d.Name)] = aws.ToString(d.Value)
		}
		live["dimensions"] = dims
	}
	if inputs["tags"] != nil {
		out, err := p.cloudwatchClient.ListTagsForResource(ctx, &cloudwatch.ListTagsForResourceInput{ResourceARN: a.AlarmArn})
		if err != nil {
			return nil, err
		}
		live["tags"] = liveTags(inputs["tags"], tagMap(out.Tags,
			func(t cloudwatchtypes.Tag) *string { return t.Key }, func(t cloudwatchtypes.Tag) *string { return t.Value }))
	}
	return live, nil
}

func anyList(xs []string) []any {
	out := make([]any, len(xs))
	for i, x := range xs {
		out[i] = x
	}
	return out
}

func (p *Provider) updateDashboard(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired DashboardConfig
	var state DashboardState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	if _, err := p.cloudwatchClient.PutDashboard(ctx, &cloudwatch.PutDashboardInput{
		DashboardName: &state.DashboardName,
		DashboardBody: &desired.DashboardBody,
	}); err != nil {
		return nil, fmt.Errorf("failed to put dashboard: %w", err)
	}
	return unchanged(req)
}

func readDashboardInputs(p *Provider, ctx context.Context, name string, _, inputs map[string]any) (map[string]any, error) {
	out, err := p.cloudwatchClient.GetDashboard(ctx, &cloudwatch.GetDashboardInput{DashboardName: &name})
	if err != nil {
		return nil, err
	}
	body := aws.ToString(out.DashboardBody)
	// AWS may reformat the JSON; only a different document is drift.
	if recorded, _ := inputs["dashboard_body"].(string); sameJSON(recorded, body) {
		body = recorded
	}
	return map[string]any{"dashboard_body": body}, nil
}

// hasReference reports whether a recorded input holds a ptr:// reference
// anywhere, which can't be compared with the live, resolved value.
func hasReference(v any) bool {
	switch v := v.(type) {
	case string:
		return strings.HasPrefix(v, "ptr://")
	case []any:
		for _, x := range v {
			if hasReference(x) {
				return true
			}
		}
	case map[string]any:
		for _, x := range v {
			if hasReference(x) {
				return true
			}
		}
	}
	return false
}
