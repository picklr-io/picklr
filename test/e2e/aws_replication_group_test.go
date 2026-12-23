package e2e

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/elasticache"
	ectypes "github.com/aws/aws-sdk-go-v2/service/elasticache/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// replicationGroupConfig is a Redis replication group: %[1]s is the
// emulator endpoint and %[2]s its settings.
const replicationGroupConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/ElastiCache.pkl"

aws {
  region = "us-east-1"
  endpoint = "%[1]s"
  accessKey = "test"
  secretKey = "test"

  replicationGroups {
    new ElastiCache.ReplicationGroup {
      name = "sessions"
      replicationGroupId = "sessions"
      numCacheClusters = 2
      %[2]s
    }
  }
}
`

// TestReplicationGroupSettings_AWS changes a replication group's settings in
// place, and checks changes made outside Picklr are drift that apply
// undoes.
func TestReplicationGroupSettings_AWS(t *testing.T) {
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
	client := elasticache.NewFromConfig(cfg)
	group := func() ectypes.ReplicationGroup {
		out, err := client.DescribeReplicationGroups(ctx, &elasticache.DescribeReplicationGroupsInput{ReplicationGroupId: aws.String("sessions")})
		require.NoError(t, err)
		require.Len(t, out.ReplicationGroups, 1)
		return out.ReplicationGroups[0]
	}

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(replicationGroupConfig, endpoint, `replicationGroupDescription = "Session store"
      nodeType = "cache.t3.micro"
      snapshotRetentionLimit = 1`))
	mustRun(t, dir, "apply", "--auto-approve")
	t.Cleanup(func() { _, _ = run(t, dir, "destroy", "--auto-approve") })
	arn := aws.ToString(group().ARN)
	out := mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	assert.NotContains(t, out, "ERROR")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// New settings update the group in place.
	writeConfig(t, dir, fmt.Sprintf(replicationGroupConfig, endpoint, `replicationGroupDescription = "Sessions and carts"
      nodeType = "cache.t3.small"
      automaticFailoverEnabled = true
      snapshotRetentionLimit = 5`))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "aws:ElastiCache.ReplicationGroup.sessions will be updated in-place")
	assert.NotContains(t, out, "will be replaced")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	g := group()
	assert.Equal(t, arn, aws.ToString(g.ARN), "same replication group")
	assert.Equal(t, "Sessions and carts", aws.ToString(g.Description))
	assert.Equal(t, "cache.t3.small", aws.ToString(g.CacheNodeType))
	assert.Equal(t, ectypes.AutomaticFailoverStatusEnabled, g.AutomaticFailover)
	assert.Equal(t, int32(5), aws.ToInt32(g.SnapshotRetentionLimit))
	out = mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// Changes made outside Picklr are drift, and apply restores them.
	_, err = client.ModifyReplicationGroup(ctx, &elasticache.ModifyReplicationGroupInput{ReplicationGroupId: aws.String("sessions"), ApplyImmediately: aws.Bool(true),
		ReplicationGroupDescription: aws.String("edited"), SnapshotRetentionLimit: aws.Int32(0)})
	require.NoError(t, err)
	out = mustRun(t, dir, "refresh")
	assert.Contains(t, out, "aws:ElastiCache.ReplicationGroup.sessions: DRIFTED")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	g = group()
	assert.Equal(t, "Sessions and carts", aws.ToString(g.Description))
	assert.Equal(t, int32(5), aws.ToInt32(g.SnapshotRetentionLimit))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")
}
