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
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestRemoteState_S3AssumeRole checks that roleArn makes the S3 backend
// assume the role, and that failing to assume it is an error naming it.
func TestRemoteState_S3AssumeRole(t *testing.T) {
	endpoint := os.Getenv(awsEndpointEnv)
	if endpoint == "" {
		t.Skipf("set %s to an AWS emulator endpoint to run", awsEndpointEnv)
	}
	resetEmulator(t, endpoint)
	t.Setenv("AWS_ACCESS_KEY_ID", "test")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "test")
	ctx := context.Background()
	cfg, err := config.LoadDefaultConfig(ctx,
		config.WithRegion("us-east-1"),
		config.WithBaseEndpoint(endpoint),
		config.WithCredentialsProvider(credentials.NewStaticCredentialsProvider("test", "test", "")),
	)
	require.NoError(t, err)
	s3c := s3.NewFromConfig(cfg, func(o *s3.Options) { o.UsePathStyle = true })
	_, err = s3c.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: aws.String("picklr-lockfile")})
	require.NoError(t, err)

	withRole := func(settings string) string {
		return strings.Replace(s3LockfileConfig, "  useLockfile = true\n", "  useLockfile = true\n"+settings, 1)
	}
	dir := t.TempDir()
	role := `  roleArn = "arn:aws:iam::123456789012:role/state-access"
  externalId = "picklr-e2e"
  sessionName = "ci"
`
	writeConfig(t, dir, fmt.Sprintf(withRole(role), endpoint, "1"))
	out := mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "1 added")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// With no credentials to assume it with, the role can't be assumed.
	t.Setenv("AWS_ACCESS_KEY_ID", "")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "")
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", os.DevNull)
	t.Setenv("AWS_CONFIG_FILE", os.DevNull)
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	out, err = run(t, dir, "plan")
	require.Error(t, err)
	assert.Contains(t, out, "assume role arn:aws:iam::123456789012:role/state-access for the s3 backend")
}
