package e2e

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/kinesis"
	"github.com/aws/aws-sdk-go-v2/service/kinesis/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// kinesisConfig is a Kinesis stream: %[1]s is the emulator endpoint, %[2]s
// its capacity settings, %[3]d its retention period and %[4]s its Team tag.
const kinesisConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/Kinesis.pkl"

aws {
  region = "us-east-1"
  endpoint = "%[1]s"
  accessKey = "test"
  secretKey = "test"

  streams {
    new Kinesis.Stream {
      name = "events"
      %[2]s
      retentionPeriodHours = %[3]d
      tags { ["Team"] = "%[4]s" }
    }
  }
}
`

// TestKinesisStream_AWS reshards a stream, changes its retention and capacity
// mode in place, and checks changes made outside Picklr are drift that apply
// undoes.
func TestKinesisStream_AWS(t *testing.T) {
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
	kc := kinesis.NewFromConfig(cfg)
	summary := func() *types.StreamDescriptionSummary {
		out, err := kc.DescribeStreamSummary(ctx, &kinesis.DescribeStreamSummaryInput{StreamName: aws.String("events")})
		require.NoError(t, err)
		return out.StreamDescriptionSummary
	}
	team := func() string {
		out, err := kc.ListTagsForStream(ctx, &kinesis.ListTagsForStreamInput{StreamName: aws.String("events")})
		require.NoError(t, err)
		for _, tg := range out.Tags {
			if aws.ToString(tg.Key) == "Team" {
				return aws.ToString(tg.Value)
			}
		}
		return ""
	}

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(kinesisConfig, endpoint, "shardCount = 1", 24, "data"))
	mustRun(t, dir, "apply", "--auto-approve")
	t.Cleanup(func() { _, _ = run(t, dir, "destroy", "--auto-approve") })
	arn := aws.ToString(summary().StreamARN)
	out := mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	assert.NotContains(t, out, "ERROR")

	// Shards, retention and a tag change in place.
	writeConfig(t, dir, fmt.Sprintf(kinesisConfig, endpoint, "shardCount = 2", 48, "platform"))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "aws:Kinesis.Stream.events will be updated in-place")
	assert.NotContains(t, out, "will be replaced")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	s := summary()
	assert.Equal(t, arn, aws.ToString(s.StreamARN))
	assert.Equal(t, int32(2), aws.ToInt32(s.OpenShardCount))
	assert.Equal(t, int32(48), aws.ToInt32(s.RetentionPeriodHours))
	assert.Equal(t, "platform", team())
	out = mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// Retention changed outside Picklr is drift, and apply restores it.
	_, err = kc.IncreaseStreamRetentionPeriod(ctx, &kinesis.IncreaseStreamRetentionPeriodInput{
		StreamName: aws.String("events"), RetentionPeriodHours: aws.Int32(72)})
	require.NoError(t, err)
	out = mustRun(t, dir, "refresh")
	assert.Contains(t, out, "aws:Kinesis.Stream.events: DRIFTED")
	assert.Contains(t, out, "retention_period_hours")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	assert.Equal(t, int32(48), aws.ToInt32(summary().RetentionPeriodHours))

	// Switching to on-demand capacity keeps the stream.
	writeConfig(t, dir, fmt.Sprintf(kinesisConfig, endpoint, `streamModeDetails { ["StreamMode"] = "ON_DEMAND" }`, 48, "platform"))
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	s = summary()
	assert.Equal(t, arn, aws.ToString(s.StreamARN))
	assert.Equal(t, types.StreamModeOnDemand, s.StreamModeDetails.StreamMode)
	out = mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")
}
