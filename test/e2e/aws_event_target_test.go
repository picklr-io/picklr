package e2e

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/eventbridge"
	"github.com/aws/aws-sdk-go-v2/service/eventbridge/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// eventTargetConfig is a scheduled rule with one target: %[1]s is the
// emulator endpoint and %[2]s the target's settings.
const eventTargetConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/EventBridge.pkl"

aws {
  region = "us-east-1"
  endpoint = "%[1]s"
  accessKey = "test"
  secretKey = "test"

  rules {
    new EventBridge.Rule { name = "nightly"; scheduleExpression = "rate(1 day)" }
  }
  targets {
    new EventBridge.Target {
      name = "nightly-job"
      rule = "ptr://aws:EventBridge.Rule/nightly/name"
      %[2]s
    }
  }
}
`

// TestEventTarget_AWS changes a target's ARN and input in place, checks a
// change made outside Picklr is drift that apply undoes, and checks a new ID
// replaces the target.
func TestEventTarget_AWS(t *testing.T) {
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
	eb := eventbridge.NewFromConfig(cfg)
	targets := func() []types.Target {
		out, err := eb.ListTargetsByRule(ctx, &eventbridge.ListTargetsByRuleInput{Rule: aws.String("nightly")})
		require.NoError(t, err)
		return out.Targets
	}
	settings := func(id, queue, input string) string {
		s := fmt.Sprintf(`id = %q
      arn = "arn:aws:sqs:us-east-1:123456789012:%s"`, id, queue)
		if input != "" {
			s += "\n      input = #\"" + input + "\"#"
		}
		return s
	}

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(eventTargetConfig, endpoint, settings("job", "jobs", "")))
	mustRun(t, dir, "apply", "--auto-approve")
	t.Cleanup(func() { _, _ = run(t, dir, "destroy", "--auto-approve") })
	out := mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	assert.NotContains(t, out, "ERROR")

	// A new ARN and input change the target in place.
	updated := fmt.Sprintf(eventTargetConfig, endpoint, settings("job", "jobs-v2", `{"mode":"full"}`))
	writeConfig(t, dir, updated)
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "aws:EventBridge.Target.nightly-job will be updated in-place")
	assert.NotContains(t, out, "will be replaced")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	ts := targets()
	require.Len(t, ts, 1)
	assert.True(t, strings.HasSuffix(aws.ToString(ts[0].Arn), ":jobs-v2"))
	assert.JSONEq(t, `{"mode":"full"}`, aws.ToString(ts[0].Input))
	out = mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// A target changed outside Picklr is drift, and apply restores it.
	_, err = eb.PutTargets(ctx, &eventbridge.PutTargetsInput{Rule: aws.String("nightly"),
		Targets: []types.Target{{Id: aws.String("job"), Arn: aws.String("arn:aws:sqs:us-east-1:123456789012:other")}}})
	require.NoError(t, err)
	out = mustRun(t, dir, "refresh")
	assert.Contains(t, out, "aws:EventBridge.Target.nightly-job: DRIFTED")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	ts = targets()
	require.Len(t, ts, 1)
	assert.True(t, strings.HasSuffix(aws.ToString(ts[0].Arn), ":jobs-v2"))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// A new ID replaces the target, leaving only the new one on the rule.
	writeConfig(t, dir, fmt.Sprintf(eventTargetConfig, endpoint, settings("job2", "jobs-v2", `{"mode":"full"}`)))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "will be replaced")
	mustRun(t, dir, "apply", "--auto-approve")
	ts = targets()
	require.Len(t, ts, 1)
	assert.Equal(t, "job2", aws.ToString(ts[0].Id))
}
