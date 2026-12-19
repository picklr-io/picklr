package e2e

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const workspaceConfig = `amends "picklr:/Config.pkl"
import "picklr:/Backend.pkl"
import "picklr:/null/Resource.pkl" as Null
%s
resources {
  new Null.Resource { name = "db"; triggers { ["version"] = "1" } }
}
`

// exerciseWorkspaces creates a "dev" workspace, applies in it, checks it is
// listed and that delete refuses while it holds resources, then destroys and
// deletes it. exists reports whether a state object exists at a key.
func exerciseWorkspaces(t *testing.T, dir string, exists func(key string) bool, defaultKey, devKey string) {
	t.Helper()

	out := mustRun(t, dir, "workspace", "new", "dev")
	assert.Contains(t, out, `Created and switched to workspace "dev"`)
	assert.True(t, exists(devKey), "workspace new creates the state at %s", devKey)

	out, err := run(t, dir, "workspace", "new", "dev")
	require.Error(t, err, out)
	assert.Contains(t, out, "already exists")

	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "1 added")
	assert.False(t, exists(defaultKey), "apply in dev must not touch the default state")

	// The list comes from the backend, not from local files.
	out = mustRun(t, dir, "workspace", "list")
	assert.Contains(t, out, "  default")
	assert.Contains(t, out, "* dev")

	mustRun(t, dir, "workspace", "select", "default")
	out, err = run(t, dir, "workspace", "select", "nope")
	require.Error(t, err, out)
	assert.Contains(t, out, `workspace "nope" does not exist`)

	out, err = run(t, dir, "workspace", "delete", "dev")
	require.Error(t, err, out)
	assert.Contains(t, out, "still manages 1 resource")
	assert.True(t, exists(devKey))

	mustRun(t, dir, "workspace", "select", "dev")
	out = mustRun(t, dir, "destroy", "--auto-approve")
	assert.Contains(t, out, "1 resources destroyed")
	mustRun(t, dir, "workspace", "select", "default")

	out = mustRun(t, dir, "workspace", "delete", "dev")
	assert.Contains(t, out, `Deleted workspace "dev"`)
	assert.False(t, exists(devKey), "workspace delete removes %s", devKey)
	assert.False(t, exists(devKey+".lock"), "workspace delete leaves no lock behind")

	out = mustRun(t, dir, "workspace", "list")
	assert.NotContains(t, out, "dev")

	// --force deletes a workspace that still has resources.
	mustRun(t, dir, "workspace", "new", "tmp")
	mustRun(t, dir, "apply", "--auto-approve")
	mustRun(t, dir, "workspace", "select", "default")
	out = mustRun(t, dir, "workspace", "delete", "--force", "tmp")
	assert.Contains(t, out, `Deleted workspace "tmp"`)
}

func TestWorkspaces_Local(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(workspaceConfig, `backend = new Backend.Local { path = "state/main.pkl" }`))
	exists := func(key string) bool {
		_, err := os.Stat(filepath.Join(dir, key))
		return err == nil
	}
	exerciseWorkspaces(t, dir, exists, "state/main.pkl", "state/main.dev.pkl")
}

func TestWorkspaces_S3(t *testing.T) {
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
	s3c := s3.NewFromConfig(cfg, func(o *s3.Options) { o.UsePathStyle = true })
	bucket := fmt.Sprintf("picklr-ws-%d", time.Now().UnixNano())
	_, err = s3c.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: aws.String(bucket)})
	require.NoError(t, err)

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(workspaceConfig, fmt.Sprintf(`backend = new Backend.S3 {
  bucket = %q
  key = "team/state.pkl"
  endpoint = %q
}`, bucket, endpoint)))
	exists := func(key string) bool {
		_, err := s3c.HeadObject(ctx, &s3.HeadObjectInput{Bucket: aws.String(bucket), Key: aws.String(key)})
		var nf *s3types.NotFound
		if errors.As(err, &nf) {
			return false
		}
		require.NoError(t, err)
		return true
	}
	exerciseWorkspaces(t, dir, exists, "team/state.pkl", "team/state.dev.pkl")
}

func TestWorkspaces_GCS(t *testing.T) {
	endpoint := os.Getenv(gcsEndpointEnv)
	if endpoint == "" {
		t.Skipf("set %s to a GCS emulator endpoint to run", gcsEndpointEnv)
	}
	bucket := fmt.Sprintf("picklr-ws-%d", time.Now().UnixNano())
	resp, err := http.Post(endpoint+"/storage/v1/b", "application/json", strings.NewReader(`{"name":"`+bucket+`"}`))
	require.NoError(t, err)
	resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(workspaceConfig, fmt.Sprintf(`backend = new Backend.Gcs {
  bucket = %q
  prefix = "team"
  endpoint = %q
}`, bucket, endpoint)))
	exists := func(key string) bool {
		resp, err := http.Get(endpoint + "/storage/v1/b/" + bucket + "/o/" + url.PathEscape(key))
		require.NoError(t, err)
		resp.Body.Close()
		return resp.StatusCode == http.StatusOK
	}
	exerciseWorkspaces(t, dir, exists, "team/state.pkl", "team/state.dev.pkl")
}
