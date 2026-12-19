package e2e

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// dynamodbConfig is a table: %[1]s is the emulator endpoint, %[2]s its settings.
const dynamodbConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/DynamoDB.pkl"

aws {
  region = "us-east-1"
  endpoint = "%[1]s"
  accessKey = "test"
  secretKey = "test"

  tables {
    new DynamoDB.Table {
      name = "jobs"
      tableName = "picklr-ddb-jobs"
      attributes { new DynamoDB.AttributeDefinition { name = "id"; type = "S" } }
      keySchema { new DynamoDB.KeySchemaElement { name = "id"; type = "HASH" } }
      %[2]s
    }
  }
}
`

// TestDynamoDB_AWS changes a table's capacity, TTL, backups, deletion
// protection and tags, checks each change is an in-place update, and that
// settings changed outside Picklr are drift that apply undoes.
func TestDynamoDB_AWS(t *testing.T) {
	endpoint := os.Getenv(awsEndpointEnv)
	if endpoint == "" {
		t.Skipf("set %s to an AWS emulator endpoint to run", awsEndpointEnv)
	}
	t.Setenv("PICKLR_STRICT_DECODE", "1")
	resetEmulator(t, endpoint)

	ctx := context.Background()
	cfg, err := config.LoadDefaultConfig(ctx, config.WithRegion("us-east-1"), config.WithBaseEndpoint(endpoint),
		config.WithCredentialsProvider(credentials.NewStaticCredentialsProvider("test", "test", "")))
	require.NoError(t, err)
	ddb := dynamodb.NewFromConfig(cfg)
	table := func() *types.TableDescription {
		out, err := ddb.DescribeTable(ctx, &dynamodb.DescribeTableInput{TableName: aws.String("picklr-ddb-jobs")})
		require.NoError(t, err)
		return out.Table
	}
	ttl := func() string {
		out, err := ddb.DescribeTimeToLive(ctx, &dynamodb.DescribeTimeToLiveInput{TableName: aws.String("picklr-ddb-jobs")})
		require.NoError(t, err)
		if out.TimeToLiveDescription == nil || out.TimeToLiveDescription.TimeToLiveStatus != types.TimeToLiveStatusEnabled {
			return ""
		}
		return aws.ToString(out.TimeToLiveDescription.AttributeName)
	}

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(dynamodbConfig, endpoint, `billingMode = "PROVISIONED"
      readCapacity = 5
      writeCapacity = 5
      ttlAttribute = "expires"
      pointInTimeRecovery = true
      tags { ["team"] = "jobs" }`))
	mustRun(t, dir, "apply", "--auto-approve")
	t.Cleanup(func() { _, _ = run(t, dir, "destroy", "--auto-approve") })
	tb := table()
	assert.EqualValues(t, 5, aws.ToInt64(tb.ProvisionedThroughput.ReadCapacityUnits))
	assert.Equal(t, "expires", ttl())
	out := mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	assert.NotContains(t, out, "ERROR")

	// Capacity, TTL, backups, deletion protection and tags change in place.
	writeConfig(t, dir, fmt.Sprintf(dynamodbConfig, endpoint, `billingMode = "PROVISIONED"
      readCapacity = 10
      writeCapacity = 20
      ttlAttribute = "expiresAt"
      pointInTimeRecovery = false
      deletionProtection = true
      tags { ["team"] = "jobs"; ["tier"] = "gold" }`))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "aws:DynamoDB.Table.jobs will be updated in-place")
	assert.NotContains(t, out, "will be replaced")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	tb = table()
	assert.EqualValues(t, 10, aws.ToInt64(tb.ProvisionedThroughput.ReadCapacityUnits))
	assert.EqualValues(t, 20, aws.ToInt64(tb.ProvisionedThroughput.WriteCapacityUnits))
	assert.True(t, aws.ToBool(tb.DeletionProtectionEnabled))
	assert.Equal(t, "expiresAt", ttl())
	out = mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// Capacity changed outside Picklr is drift, and apply restores it.
	_, err = ddb.UpdateTable(ctx, &dynamodb.UpdateTableInput{TableName: aws.String("picklr-ddb-jobs"),
		ProvisionedThroughput: &types.ProvisionedThroughput{ReadCapacityUnits: aws.Int64(1), WriteCapacityUnits: aws.Int64(1)}})
	require.NoError(t, err)
	out = mustRun(t, dir, "refresh")
	assert.Contains(t, out, "aws:DynamoDB.Table.jobs: DRIFTED")
	assert.Contains(t, out, "read_capacity")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	assert.EqualValues(t, 10, aws.ToInt64(table().ProvisionedThroughput.ReadCapacityUnits))

	// Switching to on-demand and dropping deletion protection also update in
	// place, after which the table can be destroyed.
	writeConfig(t, dir, fmt.Sprintf(dynamodbConfig, endpoint, `ttlAttribute = "expiresAt"`))
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	tb = table()
	require.NotNil(t, tb.BillingModeSummary)
	assert.Equal(t, types.BillingModePayPerRequest, tb.BillingModeSummary.BillingMode)
	assert.False(t, aws.ToBool(tb.DeletionProtectionEnabled))
	out = mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	out = mustRun(t, dir, "destroy", "--auto-approve")
	assert.Contains(t, out, "1 resources destroyed")
}
