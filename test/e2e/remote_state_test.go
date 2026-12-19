package e2e

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"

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
	_, err = ddbc.DeleteItem(ctx, &dynamodb.DeleteItemInput{
		TableName: aws.String("picklr-locks"),
		Key:       map[string]dbtypes.AttributeValue{"LockID": &dbtypes.AttributeValueMemberS{Value: "team/state.pkl"}},
	})
	require.NoError(t, err)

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
