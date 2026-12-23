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
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// addressConfig is a bucket named %[2]s and a policy referencing it: %[1]s
// is the emulator endpoint.
const addressConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/S3.pkl"

aws {
  region = "us-east-1"
  endpoint = "%[1]s"
  accessKey = "test"
  secretKey = "test"

  buckets {
    new S3.Bucket { name = "%[2]s"; bucket = "picklr-address-test" }
  }
  bucketPolicies {
    new S3.BucketPolicy {
      name = "policy"
      bucket = "ptr://aws:S3.Bucket/%[2]s/bucket"
      policy = #"{"Version":"2012-10-17","Statement":[{"Effect":"Deny","Principal":"*","Action":"s3:DeleteBucket","Resource":"arn:aws:s3:::picklr-address-test"}]}"#
    }
  }
}
`

// TestAddresses_AWS moves an AWS resource with state mv, which keeps it
// and its dependent's references, and imports one by its AWS address.
func TestAddresses_AWS(t *testing.T) {
	endpoint := os.Getenv(awsEndpointEnv)
	if endpoint == "" {
		t.Skipf("set %s to an AWS emulator endpoint to run", awsEndpointEnv)
	}
	t.Setenv("PICKLR_STRICT_DECODE", "1")
	resetEmulator(t, endpoint)

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(addressConfig, endpoint, "old"))
	mustRun(t, dir, "apply", "--auto-approve")
	t.Cleanup(func() { _, _ = run(t, dir, "destroy", "--auto-approve") })

	_, err := run(t, dir, "state", "mv", "aws:S3.Bucket.old", "aws:S3.BucketPolicy.policy")
	require.Error(t, err, "the destination is taken")
	mustRun(t, dir, "state", "mv", "aws:S3.Bucket.old", "aws:S3.Bucket.new")
	out := mustRun(t, dir, "state", "list")
	assert.Contains(t, out, "aws:S3.Bucket.new")
	assert.NotContains(t, out, "aws:S3.Bucket.old")
	writeConfig(t, dir, fmt.Sprintf(addressConfig, endpoint, "new"))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes", "the bucket and the policy referencing it are unchanged")

	// Import a bucket made outside Picklr by its AWS address.
	ctx := context.Background()
	cfg, err := config.LoadDefaultConfig(ctx, config.WithRegion("us-east-1"), config.WithBaseEndpoint(endpoint),
		config.WithCredentialsProvider(credentials.NewStaticCredentialsProvider("test", "test", "")))
	require.NoError(t, err)
	s3c := s3.NewFromConfig(cfg, func(o *s3.Options) { o.UsePathStyle = true })
	_, err = s3c.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: aws.String("picklr-address-imported")})
	require.NoError(t, err)
	mustRun(t, dir, "import", "aws:S3.Bucket.imported", "picklr-address-imported")
	out = mustRun(t, dir, "state", "list")
	assert.Contains(t, out, "aws:S3.Bucket.imported")
	out = mustRun(t, dir, "state", "show", "aws:S3.Bucket.imported")
	assert.Contains(t, out, "type     = aws:S3.Bucket")
	assert.Contains(t, out, "name     = imported")
	mustRun(t, dir, "state", "rm", "aws:S3.Bucket.imported")
	_, _ = s3c.DeleteBucket(ctx, &s3.DeleteBucketInput{Bucket: aws.String("picklr-address-imported")})
}
