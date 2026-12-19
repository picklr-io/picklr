package e2e

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatch"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// cloudwatchConfig has an alarm and a dashboard. %[1]s is the emulator
// endpoint, %[2]s extra alarm settings and %[3]s the dashboard's widget title.
const cloudwatchConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/CloudWatch.pkl"
import "picklr:/aws/SNS.pkl"

aws {
  region = "us-east-1"
  endpoint = "%[1]s"
  accessKey = "test"
  secretKey = "test"

  topics { new SNS.Topic { name = "picklr-cw-alerts" } }
  alarms {
    new CloudWatch.Alarm {
      name = "queue-depth"
      alarmName = "picklr-cw-queue-depth"
      metricName = "ApproximateNumberOfMessagesVisible"
      namespace = "AWS/SQS"
      comparisonOperator = "GreaterThanThreshold"
      %[2]s
    }
  }
  dashboards {
    new CloudWatch.Dashboard {
      name = "ops"
      dashboardName = "picklr-cw-ops"
      dashboardBody = #"{"widgets":[{"type":"text","x":0,"y":0,"width":6,"height":3,"properties":{"markdown":"%[3]s"}}]}"#
    }
  }
}
`

// TestCloudWatch_AWS changes an alarm's settings and a dashboard's body,
// checks both update in place, and that changes made outside Picklr are drift
// that apply undoes.
func TestCloudWatch_AWS(t *testing.T) {
	endpoint := os.Getenv(awsEndpointEnv)
	if endpoint == "" {
		t.Skipf("set %s to an AWS emulator endpoint to run", awsEndpointEnv)
	}
	t.Setenv("PICKLR_STRICT_DECODE", "1")
	resetEmulator(t, endpoint)

	ctx := context.Background()
	cfg, err := config.LoadDefaultConfig(ctx, config.WithRegion("us-east-1"), config.WithBaseEndpoint(endpoint),
		config.WithCredentialsProvider(credentials.NewStaticCredentialsProvider("test", "test", "")))
	require.NoError(t, err)
	cw := cloudwatch.NewFromConfig(cfg)
	alarm := func() (threshold float64, description string, dims int, actions []string) {
		out, err := cw.DescribeAlarms(ctx, &cloudwatch.DescribeAlarmsInput{AlarmNames: []string{"picklr-cw-queue-depth"}})
		require.NoError(t, err)
		require.Len(t, out.MetricAlarms, 1)
		a := out.MetricAlarms[0]
		return aws.ToFloat64(a.Threshold), aws.ToString(a.AlarmDescription), len(a.Dimensions), a.AlarmActions
	}

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(cloudwatchConfig, endpoint, "threshold = 100", "first"))
	mustRun(t, dir, "apply", "--auto-approve")
	t.Cleanup(func() { _, _ = run(t, dir, "destroy", "--auto-approve") })
	out := mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	assert.NotContains(t, out, "ERROR")

	// Every alarm setting and the dashboard body change in place.
	settings := `threshold = 50
      evaluationPeriods = 3
      alarmDescription = "Jobs are piling up"
      dimensions { ["QueueName"] = "jobs" }
      alarmActions { "ptr://aws:SNS.Topic/picklr-cw-alerts/arn" }
      treatMissingData = "notBreaching"
      tags { ["team"] = "ops" }`
	writeConfig(t, dir, fmt.Sprintf(cloudwatchConfig, endpoint, settings, "second"))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "aws:CloudWatch.Alarm.queue-depth will be updated in-place")
	assert.Contains(t, out, "aws:CloudWatch.Dashboard.ops will be updated in-place")
	assert.NotContains(t, out, "will be replaced")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 2 changed, 0 destroyed")
	threshold, description, dims, actions := alarm()
	assert.Equal(t, 50.0, threshold)
	assert.Equal(t, "Jobs are piling up", description)
	assert.Equal(t, 1, dims)
	require.Len(t, actions, 1)
	assert.Contains(t, actions[0], "picklr-cw-alerts")
	dash, err := cw.GetDashboard(ctx, &cloudwatch.GetDashboardInput{DashboardName: aws.String("picklr-cw-ops")})
	require.NoError(t, err)
	assert.Contains(t, aws.ToString(dash.DashboardBody), "second")
	out = mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// Changes made outside Picklr are drift, and apply restores them.
	_, err = cw.PutMetricAlarm(ctx, &cloudwatch.PutMetricAlarmInput{
		AlarmName: aws.String("picklr-cw-queue-depth"), MetricName: aws.String("ApproximateNumberOfMessagesVisible"),
		Namespace: aws.String("AWS/SQS"), Threshold: aws.Float64(999), ComparisonOperator: "GreaterThanThreshold",
		EvaluationPeriods: aws.Int32(3), Period: aws.Int32(60), Statistic: "Average",
	})
	require.NoError(t, err)
	_, err = cw.PutDashboard(ctx, &cloudwatch.PutDashboardInput{DashboardName: aws.String("picklr-cw-ops"), DashboardBody: aws.String(`{"widgets":[]}`)})
	require.NoError(t, err)
	out = mustRun(t, dir, "refresh")
	assert.Contains(t, out, "aws:CloudWatch.Alarm.queue-depth: DRIFTED")
	assert.Contains(t, out, "aws:CloudWatch.Dashboard.ops: DRIFTED")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 2 changed, 0 destroyed")
	threshold, description, _, _ = alarm()
	assert.Equal(t, 50.0, threshold)
	assert.Equal(t, "Jobs are piling up", description)
	dash, err = cw.GetDashboard(ctx, &cloudwatch.GetDashboardInput{DashboardName: aws.String("picklr-cw-ops")})
	require.NoError(t, err)
	assert.Contains(t, aws.ToString(dash.DashboardBody), "second")
}
