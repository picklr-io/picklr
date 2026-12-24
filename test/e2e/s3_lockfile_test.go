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

const s3LockfileConfig = `amends "picklr:/Config.pkl"
import "picklr:/Backend.pkl"
import "picklr:/null/Resource.pkl" as Null

backend = new Backend.S3 {
  bucket = "picklr-lockfile"
  key = "team/state.pkl"
  useLockfile = true
  endpoint = "%s"
}

resources {
  new Null.Resource { name = "db"; triggers { ["version"] = "%s" } }
}
`

// TestRemoteState_S3Lockfile locks S3 state with a lock object (S3
// conditional writes) instead of a DynamoDB table.
func TestRemoteState_S3Lockfile(t *testing.T) {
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
	lockExists := func() bool {
		_, err := s3c.HeadObject(ctx, &s3.HeadObjectInput{Bucket: aws.String("picklr-lockfile"), Key: aws.String("team/state.pkl.lock")})
		return err == nil
	}

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(s3LockfileConfig, endpoint, "1"))
	out := mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "1 added")
	assert.NotContains(t, out, "Warning", "locked state needs no warning")
	assert.False(t, lockExists(), "the lock object is removed after apply")

	// A lock object someone else holds stops apply.
	_, err = s3c.PutObject(ctx, &s3.PutObjectInput{
		Bucket: aws.String("picklr-lockfile"),
		Key:    aws.String("team/state.pkl.lock"),
		Body:   strings.NewReader(`{"ID":"held-by-ci","Who":"ci runner","Created":"2026-12-24T10:00:00Z"}`),
	})
	require.NoError(t, err)
	writeConfig(t, dir, fmt.Sprintf(s3LockfileConfig, endpoint, "2"))
	out, err = run(t, dir, "apply", "--auto-approve")
	require.Error(t, err, out)
	assert.Contains(t, out, "state is locked by another process (ci runner")
	assert.Contains(t, out, "picklr force-unlock held-by-ci")
	assert.True(t, lockExists(), "someone else's lock is left alone")

	out, err = run(t, dir, "force-unlock", "--force", "wrong-id")
	require.Error(t, err, out)
	assert.Contains(t, out, `not "wrong-id"`)
	out = mustRun(t, dir, "force-unlock", "--force", "held-by-ci")
	assert.Contains(t, out, "State lock released")
	assert.False(t, lockExists())

	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "Apply complete")
	assert.False(t, lockExists())

	out = mustRun(t, dir, "destroy", "--auto-approve")
	assert.Contains(t, out, "1 resources destroyed")
	assert.False(t, lockExists())
}

// TestRemoteState_UnlockedWarning checks that a backend without locking
// says so once per command, and that --lock=false doesn't add to it.
func TestRemoteState_UnlockedWarning(t *testing.T) {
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
	_, err = s3.NewFromConfig(cfg, func(o *s3.Options) { o.UsePathStyle = true }).
		CreateBucket(ctx, &s3.CreateBucketInput{Bucket: aws.String("picklr-lockfile")})
	require.NoError(t, err)

	dir := t.TempDir()
	unlocked := strings.Replace(s3LockfileConfig, "  useLockfile = true\n", "", 1)
	writeConfig(t, dir, fmt.Sprintf(unlocked, endpoint, "1"))
	out := mustRun(t, dir, "apply", "--auto-approve")
	assert.Equal(t, 1, strings.Count(out, "Warning: the s3 backend has no locking configured"), out)
	assert.Contains(t, out, "set useLockfile = true")

	writeConfig(t, dir, fmt.Sprintf(unlocked, endpoint, "2"))
	out = mustRun(t, dir, "apply", "--auto-approve", "--lock=false")
	assert.NotContains(t, out, "no locking configured")
	assert.Contains(t, out, "--lock=false")

	// Commands that don't take the lock don't warn.
	out = mustRun(t, dir, "state", "list")
	assert.NotContains(t, out, "Warning")
}
