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

// importConfig configures only the AWS provider: %[1]s is the endpoint.
const importConfig = `amends "picklr:/Config.pkl"

aws {
  region = "us-east-1"
  endpoint = "%[1]s"
  accessKey = "test"
  secretKey = "test"
}
`

// TestImportVerifies_AWS checks that import looks the resource up: a
// missing one is an error, an existing one is recorded by its identifying
// attribute, and a type that can't be looked up by ID is refused.
func TestImportVerifies_AWS(t *testing.T) {
	endpoint := os.Getenv(awsEndpointEnv)
	if endpoint == "" {
		t.Skipf("set %s to an AWS emulator endpoint to run", awsEndpointEnv)
	}
	resetEmulator(t, endpoint)
	dir := t.TempDir()
	mustRun(t, dir, "init")
	writeConfig(t, dir, fmt.Sprintf(importConfig, endpoint))

	out, err := run(t, dir, "import", "aws:S3.Bucket.missing", "picklr-import-missing")
	require.Error(t, err)
	assert.Contains(t, out, "does not exist")
	out = mustRun(t, dir, "state", "list")
	assert.NotContains(t, out, "missing")

	s3c := s3Client(t, endpoint)
	_, err = s3c.CreateBucket(context.Background(), &s3.CreateBucketInput{Bucket: aws.String("picklr-import-real")})
	require.NoError(t, err)
	mustRun(t, dir, "import", "aws:S3.Bucket.real", "picklr-import-real")
	out = mustRun(t, dir, "state", "show", "aws:S3.Bucket.real")
	assert.Contains(t, out, `name = "picklr-import-real"`)

	out, err = run(t, dir, "import", "aws:WAFv2.WebACL.acl", "some-id")
	require.Error(t, err)
	assert.Contains(t, out, "can't be imported by ID")
}

// s3Client returns an S3 client for the emulator.
func s3Client(t *testing.T, endpoint string) *s3.Client {
	t.Helper()
	cfg, err := config.LoadDefaultConfig(context.Background(), config.WithRegion("us-east-1"), config.WithBaseEndpoint(endpoint),
		config.WithCredentialsProvider(credentials.NewStaticCredentialsProvider("test", "test", "")))
	require.NoError(t, err)
	return s3.NewFromConfig(cfg, func(o *s3.Options) { o.UsePathStyle = true })
}
