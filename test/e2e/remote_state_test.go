package e2e

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	dbtypes "github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const s3BackendConfig = `amends "picklr:/Config.pkl"
import "picklr:/Backend.pkl"
import "picklr:/null/Resource.pkl" as Null

backend = new Backend.S3 {
  bucket = "picklr-state"
  key = "team/state.pkl"
  dynamodbTable = "picklr-locks"
  endpoint = "%s"
}

resources {
  new Null.Resource { name = "db"; triggers { ["version"] = "%s" } }
}
`

// TestRemoteState_S3 keeps state in S3, locked with DynamoDB, through a
// whole lifecycle.
func TestRemoteState_S3(t *testing.T) {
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
	ddbc := dynamodb.NewFromConfig(cfg)

	_, err = s3c.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: aws.String("picklr-state")})
	require.NoError(t, err)
	_, err = ddbc.CreateTable(ctx, &dynamodb.CreateTableInput{
		TableName:            aws.String("picklr-locks"),
		AttributeDefinitions: []dbtypes.AttributeDefinition{{AttributeName: aws.String("LockID"), AttributeType: dbtypes.ScalarAttributeTypeS}},
		KeySchema:            []dbtypes.KeySchemaElement{{AttributeName: aws.String("LockID"), KeyType: dbtypes.KeyTypeHash}},
		BillingMode:          dbtypes.BillingModePayPerRequest,
	})
	require.NoError(t, err)

	remoteState := func() string {
		out, err := s3c.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String("picklr-state"), Key: aws.String("team/state.pkl")})
		require.NoError(t, err)
		defer out.Body.Close()
		b, err := io.ReadAll(out.Body)
		require.NoError(t, err)
		return string(b)
	}

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(s3BackendConfig, endpoint, "1"))

	out := mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "1 added")
	assert.Contains(t, remoteState(), `name = "db"`)
	assert.NoFileExists(t, filepath.Join(dir, ".picklr", "state.pkl"), "state must not be written locally")

	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// A held lock stops apply.
	_, err = ddbc.PutItem(ctx, &dynamodb.PutItemInput{
		TableName: aws.String("picklr-locks"),
		Item: map[string]dbtypes.AttributeValue{
			"LockID": &dbtypes.AttributeValueMemberS{Value: "team/state.pkl"},
			"Info":   &dbtypes.AttributeValueMemberS{Value: "someone-else"},
		},
	})
	require.NoError(t, err)
	writeConfig(t, dir, fmt.Sprintf(s3BackendConfig, endpoint, "2"))
	out, err = run(t, dir, "apply", "--auto-approve")
	require.Error(t, err, out)
	assert.Contains(t, out, "state is locked")
	assert.Contains(t, out, "picklr force-unlock someone-else")
	out, err = run(t, dir, "force-unlock", "--force", "wrong-id")
	require.Error(t, err, out)
	out = mustRun(t, dir, "force-unlock", "--force", "someone-else")
	assert.Contains(t, out, "State lock released")

	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "Apply complete")
	assert.Contains(t, remoteState(), `["version"] = "2"`)

	// The lock is released after apply.
	item, err := ddbc.GetItem(ctx, &dynamodb.GetItemInput{
		TableName: aws.String("picklr-locks"),
		Key:       map[string]dbtypes.AttributeValue{"LockID": &dbtypes.AttributeValueMemberS{Value: "team/state.pkl"}},
	})
	require.NoError(t, err)
	assert.Empty(t, item.Item)

	// Commands still find the remote state when the configuration is broken.
	require.NoError(t, os.WriteFile(filepath.Join(dir, "main.pkl"), []byte("this is not pkl {"), 0o644))
	out = mustRun(t, dir, "state", "list")
	assert.Contains(t, out, "null_resource.db")

	out = mustRun(t, dir, "destroy", "--auto-approve")
	assert.Contains(t, out, "1 resources destroyed")
	assert.NotContains(t, remoteState(), `name = "db"`)
}

const httpBackendConfig = `amends "picklr:/Config.pkl"
import "picklr:/Backend.pkl"
import "picklr:/null/Resource.pkl" as Null

backend = new Backend.Http {
  address = "%s/state"
  lockAddress = "%s/state"
}

resources {
  new Null.Resource { name = "db"; triggers { ["version"] = "1" } }
}
`

// TestRemoteState_HTTP keeps state on an HTTP state server.
func TestRemoteState_HTTP(t *testing.T) {
	var (
		mu     sync.Mutex
		body   []byte
		locked bool
		locks  int
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case http.MethodGet:
			if body == nil {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			w.Write(body)
		case http.MethodPost:
			body, _ = io.ReadAll(r.Body)
		case "LOCK":
			if locked {
				w.WriteHeader(http.StatusLocked)
				return
			}
			locked = true
			locks++
		case "UNLOCK":
			locked = false
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(httpBackendConfig, srv.URL, srv.URL))

	out := mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "1 added")
	mu.Lock()
	assert.Contains(t, string(body), `name = "db"`)
	assert.False(t, locked, "apply releases the lock")
	assert.Equal(t, 1, locks)
	mu.Unlock()
	assert.NoFileExists(t, filepath.Join(dir, ".picklr", "state.pkl"))

	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	out = mustRun(t, dir, "destroy", "--auto-approve")
	assert.Contains(t, out, "1 resources destroyed")
	mu.Lock()
	assert.NotContains(t, string(body), `name = "db"`)
	mu.Unlock()
}

// gcsEndpointEnv points the GCS backend test at a GCS emulator such as
// fake-gcs-server (`docker run -p 4443:4443 fsouza/fake-gcs-server -scheme http`).
const gcsEndpointEnv = "PICKLR_TEST_GCS_ENDPOINT"

const gcsBackendConfig = `amends "picklr:/Config.pkl"
import "picklr:/Backend.pkl"
import "picklr:/null/Resource.pkl" as Null

backend = new Backend.Gcs {
  bucket = "%s"
  prefix = "team"
  endpoint = "%s"
}

resources {
  new Null.Resource { name = "db"; triggers { ["version"] = "1" } }
}
`

// TestRemoteState_GCS keeps state in a GCS bucket, locked with a lock object.
func TestRemoteState_GCS(t *testing.T) {
	endpoint := os.Getenv(gcsEndpointEnv)
	if endpoint == "" {
		t.Skipf("set %s to a GCS emulator endpoint to run", gcsEndpointEnv)
	}
	bucket := fmt.Sprintf("picklr-state-%d", time.Now().UnixNano())
	resp, err := http.Post(endpoint+"/storage/v1/b", "application/json", strings.NewReader(`{"name":"`+bucket+`"}`))
	require.NoError(t, err)
	resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)

	object := func(name string) (string, bool) {
		resp, err := http.Get(endpoint + "/storage/v1/b/" + bucket + "/o/" + url.PathEscape(name) + "?alt=media")
		require.NoError(t, err)
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return string(b), resp.StatusCode == http.StatusOK
	}

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(gcsBackendConfig, bucket, endpoint))

	out := mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "1 added")
	body, ok := object("team/state.pkl")
	require.True(t, ok)
	assert.Contains(t, body, `name = "db"`)
	_, locked := object("team/state.pkl.lock")
	assert.False(t, locked, "apply releases the lock")

	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// A held lock stops destroy.
	resp, err = http.Post(endpoint+"/upload/storage/v1/b/"+bucket+"/o?uploadType=media&name=team/state.pkl.lock",
		"application/json", strings.NewReader(`{"ID":"other","Who":"someone"}`))
	require.NoError(t, err)
	resp.Body.Close()
	out, err = run(t, dir, "destroy", "--auto-approve")
	require.Error(t, err, out)
	assert.Contains(t, out, "(someone")
	assert.Contains(t, out, "picklr force-unlock other")
	out = mustRun(t, dir, "force-unlock", "--force", "other")
	assert.Contains(t, out, "State lock released")
	_, locked = object("team/state.pkl.lock")
	assert.False(t, locked)

	out = mustRun(t, dir, "destroy", "--auto-approve")
	assert.Contains(t, out, "1 resources destroyed")
	body, _ = object("team/state.pkl")
	assert.NotContains(t, body, `name = "db"`)
}

const migrateConfig = `amends "picklr:/Config.pkl"
import "picklr:/Backend.pkl"
import "picklr:/null/Resource.pkl" as Null
%s
resources {
  new Null.Resource { name = "db"; triggers { ["version"] = "1" } }
}
`

// TestStateMigrate moves local state to an HTTP backend.
func TestStateMigrate(t *testing.T) {
	var (
		mu   sync.Mutex
		body []byte
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case http.MethodGet:
			if body == nil {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			w.Write(body)
		case http.MethodPost:
			body, _ = io.ReadAll(r.Body)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(migrateConfig, ""))
	mustRun(t, dir, "apply", "--auto-approve")

	// Switching backends doesn't silently start from empty state.
	remote := fmt.Sprintf(migrateConfig, fmt.Sprintf(`backend = new Backend.Http { address = "%s/state" }`, srv.URL))
	writeConfig(t, dir, remote)
	out, err := run(t, dir, "plan")
	require.Error(t, err, out)
	assert.Contains(t, out, "picklr state migrate")
	out, err = run(t, dir, "apply", "--auto-approve")
	require.Error(t, err, out)
	mu.Lock()
	assert.Nil(t, body, "nothing written to the new backend")
	mu.Unlock()

	out = mustRun(t, dir, "state", "migrate")
	assert.Contains(t, out, "Copied 1 resource(s)")
	mu.Lock()
	assert.Contains(t, string(body), `name = "db"`)
	mu.Unlock()

	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")
	out = mustRun(t, dir, "state", "migrate")
	assert.Contains(t, out, "Nothing to migrate")

	// pull and push round-trip; an older copy is refused.
	pulled := mustRun(t, dir, "state", "pull")
	assert.Contains(t, pulled, `name = "db"`)
	file := filepath.Join(dir, "pulled.pkl")
	require.NoError(t, os.WriteFile(file, []byte(pulled), 0o644))
	out = mustRun(t, dir, "state", "push", file)
	assert.Contains(t, out, "Pushed 1 resource(s)")

	older := strings.Replace(pulled, "serial = 1", "serial = 0", 1)
	require.NotEqual(t, pulled, older)
	require.NoError(t, os.WriteFile(file, []byte(older), 0o644))
	out, err = run(t, dir, "state", "push", file)
	require.Error(t, err, out)
	assert.Contains(t, out, "older than the current")

	// Going back to local state also needs a migration, since the local file
	// is still there; with --force the remote copy wins.
	writeConfig(t, dir, fmt.Sprintf(migrateConfig, ""))
	out, err = run(t, dir, "plan")
	require.Error(t, err, out)
	assert.Contains(t, out, "picklr state migrate")
	out, err = run(t, dir, "state", "migrate")
	assert.NoError(t, err, out)
	assert.Contains(t, out, "already holds this state")
	out = mustRun(t, dir, "destroy", "--auto-approve")
	assert.Contains(t, out, "1 resources destroyed")
}
