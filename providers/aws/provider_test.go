package aws

import (
	"context"
	"testing"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConfigure_UsesConfiguredRegion(t *testing.T) {
	t.Setenv("AWS_REGION", "us-west-2")
	p := New()

	resp, err := p.Configure(context.Background(), &pb.ConfigureRequest{ConfigJson: []byte(`{"region":"eu-west-1"}`)})
	require.NoError(t, err)
	assert.Empty(t, resp.Diagnostics)
	assert.Equal(t, "eu-west-1", p.Region())

	// Reconfiguring with another region rebuilds the clients.
	_, err = p.Configure(context.Background(), &pb.ConfigureRequest{ConfigJson: []byte(`{"region":"ap-south-1"}`)})
	require.NoError(t, err)
	assert.Equal(t, "ap-south-1", p.Region())
}

func TestConfigure_FallsBackToEnvironment(t *testing.T) {
	t.Setenv("AWS_REGION", "us-west-2")
	p := New()
	_, err := p.Configure(context.Background(), &pb.ConfigureRequest{})
	require.NoError(t, err)
	assert.Equal(t, "us-west-2", p.Region())
}

func TestConfigure_InvalidJSON(t *testing.T) {
	resp, err := New().Configure(context.Background(), &pb.ConfigureRequest{ConfigJson: []byte(`{`)})
	require.NoError(t, err)
	require.Len(t, resp.Diagnostics, 1)
	assert.Equal(t, pb.Diagnostic_ERROR, resp.Diagnostics[0].Severity)
}

func TestDelete_RoutesThroughApply(t *testing.T) {
	t.Setenv("AWS_REGION", "us-east-1")
	// Glue jobs are not implemented yet; the error proves Delete dispatched on type
	// instead of returning gRPC Unimplemented.
	_, err := New().Delete(context.Background(), &pb.DeleteRequest{Type: "aws:Glue.Job", Id: "job-1"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "aws:Glue.Job is not implemented yet")
}

func TestRead_ReturnsRecordedState(t *testing.T) {
	state := []byte(`{"id":"bucket-1"}`)
	resp, err := New().Read(context.Background(), &pb.ReadRequest{Type: "aws:S3.Bucket", Id: "bucket-1", CurrentStateJson: state})
	require.NoError(t, err)
	assert.True(t, resp.Exists)
	assert.Equal(t, state, resp.NewStateJson)
}
