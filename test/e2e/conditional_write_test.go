package e2e

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/picklr-io/picklr/internal/eval"
	"github.com/picklr-io/picklr/internal/ir"
	"github.com/picklr-io/picklr/internal/state"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// checkConditionalWrites runs two backends on the same remote state, as two
// processes would: a write based on a state the other has since replaced
// is refused, and nothing is overwritten.
func checkConditionalWrites(t *testing.T, settings map[string]string) {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	evaluator := eval.NewEvaluator(dir)
	open := func() state.Backend {
		b, err := state.Open(settings, dir, state.DefaultWorkspace, evaluator)
		require.NoError(t, err)
		return b
	}
	st := func(serial int) *ir.State {
		return &ir.State{Version: 1, Serial: serial, Lineage: "l"}
	}

	// Both see no state; only the first to create it wins.
	a, b := open(), open()
	_, err := a.Read(ctx)
	require.NoError(t, err)
	_, err = b.Read(ctx)
	require.NoError(t, err)
	require.NoError(t, a.Write(ctx, st(1)))
	err = b.Write(ctx, st(1))
	require.ErrorIs(t, err, state.ErrStateChanged)

	// Writes chain on what the process itself wrote.
	require.NoError(t, a.Write(ctx, st(2)))
	require.NoError(t, a.Write(ctx, st(3)))

	// b read serial 3, a moves on, b's write is refused.
	_, err = b.Read(ctx)
	require.NoError(t, err)
	require.NoError(t, a.Write(ctx, st(4)))
	err = b.Write(ctx, st(99))
	require.ErrorIs(t, err, state.ErrStateChanged)
	assert.Contains(t, err.Error(), "was not written")
	got, err := open().Read(ctx)
	require.NoError(t, err)
	assert.Equal(t, 4, got.Serial, "a's state survives")

	// After reading again, b can write.
	_, err = b.Read(ctx)
	require.NoError(t, err)
	require.NoError(t, b.Write(ctx, st(5)))

	// A backend that never read writes unconditionally, as before.
	require.NoError(t, open().Write(ctx, st(6)))
}

func TestConditionalWrites_S3(t *testing.T) {
	endpoint := os.Getenv(awsEndpointEnv)
	if endpoint == "" {
		t.Skipf("set %s to an AWS emulator endpoint to run", awsEndpointEnv)
	}
	t.Setenv("AWS_ACCESS_KEY_ID", "test")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "test")
	ctx := context.Background()
	cfg, err := config.LoadDefaultConfig(ctx,
		config.WithRegion("us-east-1"),
		config.WithBaseEndpoint(endpoint),
		config.WithCredentialsProvider(credentials.NewStaticCredentialsProvider("test", "test", "")),
	)
	require.NoError(t, err)
	bucket := fmt.Sprintf("picklr-cond-%d", time.Now().UnixNano())
	_, err = s3.NewFromConfig(cfg, func(o *s3.Options) { o.UsePathStyle = true }).
		CreateBucket(ctx, &s3.CreateBucketInput{Bucket: aws.String(bucket)})
	require.NoError(t, err)
	checkConditionalWrites(t, map[string]string{"type": "s3", "bucket": bucket, "key": "state.pkl", "endpoint": endpoint})
}

func TestConditionalWrites_GCS(t *testing.T) {
	endpoint := os.Getenv(gcsEndpointEnv)
	if endpoint == "" {
		t.Skipf("set %s to a GCS emulator endpoint to run", gcsEndpointEnv)
	}
	bucket := fmt.Sprintf("picklr-cond-%d", time.Now().UnixNano())
	resp, err := http.Post(endpoint+"/storage/v1/b", "application/json", strings.NewReader(`{"name":"`+bucket+`"}`))
	require.NoError(t, err)
	resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	checkConditionalWrites(t, map[string]string{"type": "gcs", "bucket": bucket, "key": "state.pkl", "endpoint": endpoint})
}
