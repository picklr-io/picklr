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
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const s3BucketConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/S3.pkl"

aws {
  region = "us-east-1"
  endpoint = "%s"
  accessKey = "test"
  secretKey = "test"
  buckets {
    new S3.Bucket {
      name = "assets"
      bucket = "picklr-it-assets"
      acl = "%s"
      versioning = %t
      forceDestroy = %t
      tags { ["team"] = "%s" }
    }
  }
}
`

// TestS3Bucket_AWS checks that bucket settings are applied, change in place,
// and that forceDestroy empties a bucket before deleting it.
func TestS3Bucket_AWS(t *testing.T) {
	endpoint := os.Getenv(awsEndpointEnv)
	if endpoint == "" {
		t.Skipf("set %s to an AWS emulator endpoint to run", awsEndpointEnv)
	}
	t.Setenv("PICKLR_STRICT_DECODE", "1")
	resetEmulator(t, endpoint)

	ctx := context.Background()
	cfg, err := config.LoadDefaultConfig(ctx,
		config.WithRegion("us-east-1"),
		config.WithBaseEndpoint(endpoint),
		config.WithCredentialsProvider(credentials.NewStaticCredentialsProvider("test", "test", "")),
	)
	require.NoError(t, err)
	s3c := s3.NewFromConfig(cfg, func(o *s3.Options) { o.UsePathStyle = true })
	bucket := aws.String("picklr-it-assets")

	tags := func() map[string]string {
		out, err := s3c.GetBucketTagging(ctx, &s3.GetBucketTaggingInput{Bucket: bucket})
		require.NoError(t, err)
		m := map[string]string{}
		for _, tag := range out.TagSet {
			m[aws.ToString(tag.Key)] = aws.ToString(tag.Value)
		}
		return m
	}
	versioning := func() s3types.BucketVersioningStatus {
		out, err := s3c.GetBucketVersioning(ctx, &s3.GetBucketVersioningInput{Bucket: bucket})
		require.NoError(t, err)
		return out.Status
	}
	publicRead := func() bool {
		out, err := s3c.GetBucketAcl(ctx, &s3.GetBucketAclInput{Bucket: bucket})
		require.NoError(t, err)
		for _, g := range out.Grants {
			if g.Grantee != nil && strings.HasSuffix(aws.ToString(g.Grantee.URI), "/global/AllUsers") {
				return true
			}
		}
		return false
	}

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(s3BucketConfig, endpoint, "public-read", true, false, "web"))
	mustRun(t, dir, "apply", "--auto-approve")
	assert.Equal(t, map[string]string{"team": "web"}, tags())
	assert.Equal(t, s3types.BucketVersioningStatusEnabled, versioning())
	assert.True(t, publicRead())

	out := mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// Settings change in place.
	writeConfig(t, dir, fmt.Sprintf(s3BucketConfig, endpoint, "private", false, false, "data"))
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	assert.Equal(t, map[string]string{"team": "data"}, tags())
	assert.Equal(t, s3types.BucketVersioningStatusSuspended, versioning())
	assert.False(t, publicRead())

	// A bucket with objects can't be destroyed without forceDestroy...
	_, err = s3c.PutObject(ctx, &s3.PutObjectInput{Bucket: bucket, Key: aws.String("a.txt"), Body: strings.NewReader("a")})
	require.NoError(t, err)
	out, err = run(t, dir, "destroy", "--auto-approve")
	require.Error(t, err, out)
	assert.Contains(t, out, "forceDestroy")

	// ...and is emptied first with it.
	writeConfig(t, dir, fmt.Sprintf(s3BucketConfig, endpoint, "private", false, true, "data"))
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	mustRun(t, dir, "destroy", "--auto-approve")
	_, err = s3c.HeadBucket(ctx, &s3.HeadBucketInput{Bucket: bucket})
	assert.Error(t, err, "bucket should be gone")
}
