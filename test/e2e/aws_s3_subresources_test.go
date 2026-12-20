package e2e

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// s3SubresourcesConfig is a bucket with a policy, lifecycle rules and a
// Lambda notification: %[1]s is the emulator endpoint, %[2]s the action the
// policy allows, %[3]d the days before objects expire and %[4]s the
// notification's events.
const s3SubresourcesConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/S3.pkl"

aws {
  region = "us-east-1"
  endpoint = "%[1]s"
  accessKey = "test"
  secretKey = "test"

  buckets {
    new S3.Bucket { name = "uploads"; bucket = "picklr-uploads" }
  }
  bucketPolicies {
    new S3.BucketPolicy {
      name = "uploads"
      bucket = "ptr://aws:S3.Bucket/uploads/bucket"
      policy = #"{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":{"AWS":"arn:aws:iam::123456789012:root"},"Action":"%[2]s","Resource":"arn:aws:s3:::picklr-uploads/*"}]}"#
    }
  }
  bucketLifecycles {
    new S3.BucketLifecycle {
      name = "uploads"
      bucket = "ptr://aws:S3.Bucket/uploads/bucket"
      rules {
        new S3.LifecycleRule { id = "expire"; expiration { days = %[3]d } }
      }
    }
  }
  bucketNotifications {
    new S3.BucketNotification {
      name = "uploads"
      bucket = "ptr://aws:S3.Bucket/uploads/bucket"
      lambdaFunctionConfigurations {
        new S3.LambdaFunctionConfiguration {
          lambdaFunctionArn = "arn:aws:lambda:us-east-1:123456789012:function:thumbnail"
          events { %[4]s }
        }
      }
    }
  }
}
`

// TestS3Subresources_AWS changes a bucket's policy, lifecycle rules and
// notifications in place, and checks changes made outside Picklr are drift
// that apply undoes.
func TestS3Subresources_AWS(t *testing.T) {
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
	sc := s3.NewFromConfig(cfg, func(o *s3.Options) { o.UsePathStyle = true })
	bucket := aws.String("picklr-uploads")
	policy := func() string {
		out, err := sc.GetBucketPolicy(ctx, &s3.GetBucketPolicyInput{Bucket: bucket})
		require.NoError(t, err)
		return aws.ToString(out.Policy)
	}
	expiry := func() int32 {
		out, err := sc.GetBucketLifecycleConfiguration(ctx, &s3.GetBucketLifecycleConfigurationInput{Bucket: bucket})
		require.NoError(t, err)
		require.Len(t, out.Rules, 1)
		return aws.ToInt32(out.Rules[0].Expiration.Days)
	}
	events := func() []types.Event {
		out, err := sc.GetBucketNotificationConfiguration(ctx, &s3.GetBucketNotificationConfigurationInput{Bucket: bucket})
		require.NoError(t, err)
		require.Len(t, out.LambdaFunctionConfigurations, 1)
		return out.LambdaFunctionConfigurations[0].Events
	}

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(s3SubresourcesConfig, endpoint, "s3:GetObject", 30, `"s3:ObjectCreated:*"`))
	mustRun(t, dir, "apply", "--auto-approve")
	t.Cleanup(func() { _, _ = run(t, dir, "destroy", "--auto-approve") })
	out := mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	assert.NotContains(t, out, "ERROR")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// A new policy action, expiry and events change all three in place.
	updated := fmt.Sprintf(s3SubresourcesConfig, endpoint, "s3:PutObject", 7, `"s3:ObjectCreated:*" "s3:ObjectRemoved:*"`)
	writeConfig(t, dir, updated)
	out = mustRun(t, dir, "plan")
	for _, typ := range []string{"BucketPolicy", "BucketLifecycle", "BucketNotification"} {
		assert.Contains(t, out, "aws:S3."+typ+".uploads will be updated in-place")
	}
	assert.NotContains(t, out, "will be replaced")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 3 changed, 0 destroyed")
	assert.Contains(t, policy(), "s3:PutObject")
	assert.Equal(t, int32(7), expiry())
	assert.ElementsMatch(t, []types.Event{"s3:ObjectCreated:*", "s3:ObjectRemoved:*"}, events())
	out = mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// Changes outside Picklr are drift, and apply restores the configuration.
	// (Deleting the policy or notifications outright reads as a deleted
	// resource, which the next apply recreates.)
	_, err = sc.PutBucketPolicy(ctx, &s3.PutBucketPolicyInput{Bucket: bucket,
		Policy: aws.String(`{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":"*","Action":"s3:GetObject","Resource":"arn:aws:s3:::picklr-uploads/*"}]}`)})
	require.NoError(t, err)
	_, err = sc.PutBucketLifecycleConfiguration(ctx, &s3.PutBucketLifecycleConfigurationInput{Bucket: bucket,
		LifecycleConfiguration: &types.BucketLifecycleConfiguration{Rules: []types.LifecycleRule{{
			ID: aws.String("expire"), Status: types.ExpirationStatusEnabled,
			Filter:     &types.LifecycleRuleFilter{Prefix: aws.String("")},
			Expiration: &types.LifecycleExpiration{Days: aws.Int32(90)},
		}}}})
	require.NoError(t, err)
	_, err = sc.PutBucketNotificationConfiguration(ctx, &s3.PutBucketNotificationConfigurationInput{Bucket: bucket,
		NotificationConfiguration: &types.NotificationConfiguration{LambdaFunctionConfigurations: []types.LambdaFunctionConfiguration{{
			LambdaFunctionArn: aws.String("arn:aws:lambda:us-east-1:123456789012:function:thumbnail"),
			Events:            []types.Event{"s3:ObjectCreated:*"},
		}}}})
	require.NoError(t, err)
	out = mustRun(t, dir, "refresh")
	for _, typ := range []string{"BucketPolicy", "BucketLifecycle", "BucketNotification"} {
		assert.Contains(t, out, "aws:S3."+typ+".uploads: DRIFTED")
	}
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 3 changed, 0 destroyed")
	assert.Contains(t, policy(), "s3:PutObject")
	assert.Equal(t, int32(7), expiry())
	assert.Len(t, events(), 2)
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")
}
