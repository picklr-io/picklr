package e2e

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/rds"
	"github.com/aws/aws-sdk-go-v2/service/rds/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// dbClusterConfig is an Aurora cluster: %[1]s is the emulator endpoint and
// %[2]s its settings.
const dbClusterConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/RDS.pkl"

aws {
  region = "us-east-1"
  endpoint = "%[1]s"
  accessKey = "test"
  secretKey = "test"

  dbClusters {
    new RDS.DBCluster {
      name = "orders"
      identifier = "picklr-orders"
      engine = "aurora-postgresql"
      masterUsername = "app"
      masterUserPassword = "Passw0rd1x"
      %[2]s
    }
  }
}
`

// TestDBCluster_AWS changes a cluster's backup and protection settings in
// place, and checks a change made outside Picklr is drift that apply undoes.
func TestDBCluster_AWS(t *testing.T) {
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
	rc := rds.NewFromConfig(cfg)
	cluster := func() types.DBCluster {
		out, err := rc.DescribeDBClusters(ctx, &rds.DescribeDBClustersInput{DBClusterIdentifier: aws.String("picklr-orders")})
		require.NoError(t, err)
		require.Len(t, out.DBClusters, 1)
		return out.DBClusters[0]
	}

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(dbClusterConfig, endpoint, "backupRetentionPeriod = 1"))
	mustRun(t, dir, "apply", "--auto-approve")
	t.Cleanup(func() { _, _ = run(t, dir, "destroy", "--auto-approve") })
	arn := aws.ToString(cluster().DBClusterArn)
	out := mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	assert.NotContains(t, out, "ERROR")

	// New backup settings and deletion protection change the cluster in place.
	protected := `backupRetentionPeriod = 7
      preferredBackupWindow = "03:00-04:00"
      deletionProtection = true`
	writeConfig(t, dir, fmt.Sprintf(dbClusterConfig, endpoint, protected))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "aws:RDS.DBCluster.orders will be updated in-place")
	assert.NotContains(t, out, "will be replaced")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	c := cluster()
	assert.Equal(t, arn, aws.ToString(c.DBClusterArn), "same cluster")
	assert.Equal(t, int32(7), aws.ToInt32(c.BackupRetentionPeriod))
	assert.Equal(t, "03:00-04:00", aws.ToString(c.PreferredBackupWindow))
	assert.True(t, aws.ToBool(c.DeletionProtection))
	out = mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// A retention period changed outside Picklr is drift, and apply restores it.
	_, err = rc.ModifyDBCluster(ctx, &rds.ModifyDBClusterInput{DBClusterIdentifier: aws.String("picklr-orders"),
		BackupRetentionPeriod: aws.Int32(3), ApplyImmediately: aws.Bool(true)})
	require.NoError(t, err)
	out = mustRun(t, dir, "refresh")
	assert.Contains(t, out, "aws:RDS.DBCluster.orders: DRIFTED")
	assert.Contains(t, out, "backup_retention_period")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	assert.Equal(t, int32(7), aws.ToInt32(cluster().BackupRetentionPeriod))

	// Removing deletion protection lets the cluster be destroyed.
	writeConfig(t, dir, fmt.Sprintf(dbClusterConfig, endpoint, "backupRetentionPeriod = 7"))
	mustRun(t, dir, "apply", "--auto-approve")
	assert.False(t, aws.ToBool(cluster().DeletionProtection))
	out = mustRun(t, dir, "destroy", "--auto-approve")
	assert.NotContains(t, out, "ERROR")
}
