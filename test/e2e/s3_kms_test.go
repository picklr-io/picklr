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
	"github.com/aws/aws-sdk-go-v2/service/kms"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestRemoteState_S3KMS checks that kmsKeyId writes state encrypted with
// that KMS key (SSE-KMS).
func TestRemoteState_S3KMS(t *testing.T) {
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
	key, err := kms.NewFromConfig(cfg).CreateKey(ctx, &kms.CreateKeyInput{})
	require.NoError(t, err)
	keyARN := aws.ToString(key.KeyMetadata.Arn)

	dir := t.TempDir()
	withKMS := strings.Replace(s3LockfileConfig, "  useLockfile = true\n", "  useLockfile = true\n  kmsKeyId = \""+keyARN+"\"\n", 1)
	writeConfig(t, dir, fmt.Sprintf(withKMS, endpoint, "1"))
	out := mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "1 added")

	head, err := s3c.HeadObject(ctx, &s3.HeadObjectInput{Bucket: aws.String("picklr-lockfile"), Key: aws.String("team/state.pkl")})
	require.NoError(t, err)
	assert.Equal(t, s3types.ServerSideEncryptionAwsKms, head.ServerSideEncryption)
	assert.Contains(t, aws.ToString(head.SSEKMSKeyId), aws.ToString(key.KeyMetadata.KeyId))

	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// Dropping the key changes how state is written, not where it lives,
	// so it isn't a backend change.
	writeConfig(t, dir, fmt.Sprintf(s3LockfileConfig, endpoint, "1"))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")
}
