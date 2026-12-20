package e2e

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/cloudtrail"
	"github.com/aws/aws-sdk-go-v2/service/cloudtrail/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// trailConfig is a trail logging to a bucket: %[1]s is the emulator endpoint
// and %[2]s the trail's settings.
const trailConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/S3.pkl"
import "picklr:/aws/CloudTrail.pkl"

aws {
  region = "us-east-1"
  endpoint = "%[1]s"
  accessKey = "test"
  secretKey = "test"

  buckets {
    new S3.Bucket {
      name = "audit"
      bucket = "picklr-audit-logs"
    }
  }
  trails {
    new CloudTrail.Trail {
      name = "audit"
      trailName = "picklr-audit"
      s3BucketName = "ptr://aws:S3.Bucket/audit/bucket"
      %[2]s
    }
  }
}
`

// TestCloudTrailTrail_AWS checks a new trail logs, changes its settings and
// logging in place, and checks a change made outside Picklr is drift that
// apply undoes.
func TestCloudTrailTrail_AWS(t *testing.T) {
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
	ct := cloudtrail.NewFromConfig(cfg)
	trail := func() *types.Trail {
		out, err := ct.GetTrail(ctx, &cloudtrail.GetTrailInput{Name: aws.String("picklr-audit")})
		require.NoError(t, err)
		return out.Trail
	}
	logging := func() bool {
		out, err := ct.GetTrailStatus(ctx, &cloudtrail.GetTrailStatusInput{Name: aws.String("picklr-audit")})
		require.NoError(t, err)
		return aws.ToBool(out.IsLogging)
	}

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(trailConfig, endpoint, ""))
	mustRun(t, dir, "apply", "--auto-approve")
	t.Cleanup(func() { _, _ = run(t, dir, "destroy", "--auto-approve") })
	arn := aws.ToString(trail().TrailARN)
	assert.True(t, logging(), "a new trail logs")
	out := mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	assert.NotContains(t, out, "ERROR")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// New settings and stopping logging change the trail in place.
	writeConfig(t, dir, fmt.Sprintf(trailConfig, endpoint, `s3KeyPrefix = "audit"
      isMultiRegionTrail = true
      includeGlobalServiceEvents = false
      enableLogging = false`))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "aws:CloudTrail.Trail.audit will be updated in-place")
	assert.NotContains(t, out, "will be replaced")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	tr := trail()
	assert.Equal(t, arn, aws.ToString(tr.TrailARN), "same trail")
	assert.Equal(t, "audit", aws.ToString(tr.S3KeyPrefix))
	assert.True(t, aws.ToBool(tr.IsMultiRegionTrail))
	assert.False(t, aws.ToBool(tr.IncludeGlobalServiceEvents))
	assert.False(t, logging())
	out = mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// Logging started outside Picklr is drift, and apply stops it again.
	_, err = ct.StartLogging(ctx, &cloudtrail.StartLoggingInput{Name: aws.String("picklr-audit")})
	require.NoError(t, err)
	out = mustRun(t, dir, "refresh")
	assert.Contains(t, out, "aws:CloudTrail.Trail.audit: DRIFTED")
	assert.Contains(t, out, "enable_logging")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	assert.False(t, logging())
}
