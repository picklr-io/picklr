package aws

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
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

func TestRead_UncheckedTypeReturnsRecordedState(t *testing.T) {
	state := []byte(`{"id":"wg-1"}`)
	resp, err := New().Read(context.Background(), &pb.ReadRequest{Type: "aws:Athena.Workgroup", Id: "wg-1", CurrentStateJson: state})
	require.NoError(t, err)
	assert.True(t, resp.Exists)
	assert.Equal(t, state, resp.NewStateJson)
}

func TestPlanByAttributes(t *testing.T) {
	plan := func(typ, prior, desired string) *pb.PlanResponse {
		t.Helper()
		resp, err := planByAttributes(&pb.PlanRequest{
			Type:              typ,
			DesiredConfigJson: []byte(desired),
			PriorStateJson:    []byte(`{"arn":"x"}`),
			PriorInputsJson:   []byte(prior),
		})
		require.NoError(t, err)
		return resp
	}

	resp := plan("aws:SNS.Topic", `{"name":"t","display_name":"a"}`, `{"name":"t","display_name":"b"}`)
	assert.Equal(t, pb.PlanResponse_UPDATE, resp.Action)
	assert.Equal(t, []string{"display_name"}, resp.ChangedAttributes)

	resp = plan("aws:SNS.Topic", `{"name":"t","display_name":"a"}`, `{"name":"u","display_name":"b"}`)
	assert.Equal(t, pb.PlanResponse_REPLACE, resp.Action)
	assert.Equal(t, []string{"name"}, resp.RequiresReplace)

	resp = plan("aws:EC2.Vpc", `{"cidr_block":"10.0.0.0/16"}`, `{"cidr_block":"10.1.0.0/16"}`)
	assert.Equal(t, pb.PlanResponse_REPLACE, resp.Action)
	assert.Equal(t, []string{"cidr_block"}, resp.RequiresReplace)

	resp = plan("aws:SNS.Topic", `{"name":"t"}`, `{"name":"t"}`)
	assert.Equal(t, pb.PlanResponse_NOOP, resp.Action)

	// Without recorded inputs, recreate.
	resp, err := planByAttributes(&pb.PlanRequest{Type: "aws:SNS.Topic", DesiredConfigJson: []byte(`{}`), PriorStateJson: []byte(`{}`)})
	require.NoError(t, err)
	assert.Equal(t, pb.PlanResponse_REPLACE, resp.Action)
}

func TestTagChanges(t *testing.T) {
	set, remove := tagChanges(map[string]string{"a": "1", "b": "2"}, map[string]string{"a": "1", "b": "3", "c": "4"})
	assert.Equal(t, map[string]string{"b": "3", "c": "4"}, set)
	assert.Empty(t, remove)
	set, remove = tagChanges(map[string]string{"a": "1", "b": "2"}, nil)
	assert.Empty(t, set)
	assert.Equal(t, []string{"a", "b"}, remove)
}

func TestReadCode(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "fn.zip")
	require.NoError(t, os.WriteFile(path, []byte("zip"), 0o644))

	got, err := readCode(path)
	require.NoError(t, err)
	assert.Equal(t, "zip", string(got))

	uri := (&url.URL{Scheme: "file", Path: filepath.ToSlash(path)}).String()
	if runtime.GOOS == "windows" {
		uri = "file:///" + filepath.ToSlash(path)
	}
	got, err = readCode(uri)
	require.NoError(t, err)
	assert.Equal(t, "zip", string(got))

	_, err = readCode("")
	assert.Error(t, err)
}
