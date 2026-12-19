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

// rdsConfig is a DB instance: %[1]s is the emulator endpoint, %[2]s its
// class and %[3]s further settings.
const rdsConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/RDS.pkl"

aws {
  region = "us-east-1"
  endpoint = "%[1]s"
  accessKey = "test"
  secretKey = "test"

  dbInstances {
    new RDS.Instance {
      name = "db"
      identifier = "picklr-rds-db"
      engine = "postgres"
      instanceClass = "%[2]s"
      masterUsername = "picklr"
      masterUserPassword = "picklr-secret-1"
      %[3]s
    }
  }
}
`

// TestRDSInstance_AWS changes a DB instance's class, storage, backups,
// Multi-AZ, deletion protection and tags in place, and checks a class changed
// outside Picklr is drift that apply undoes.
func TestRDSInstance_AWS(t *testing.T) {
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
	rdsc := rds.NewFromConfig(cfg)
	instance := func() types.DBInstance {
		out, err := rdsc.DescribeDBInstances(ctx, &rds.DescribeDBInstancesInput{DBInstanceIdentifier: aws.String("picklr-rds-db")})
		require.NoError(t, err)
		require.Len(t, out.DBInstances, 1)
		return out.DBInstances[0]
	}

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(rdsConfig, endpoint, "db.t3.micro", `backupRetentionPeriod = 7
      tags { ["team"] = "data" }`))
	mustRun(t, dir, "apply", "--auto-approve")
	t.Cleanup(func() { _, _ = run(t, dir, "destroy", "--auto-approve") })
	db := instance()
	assert.EqualValues(t, 7, aws.ToInt32(db.BackupRetentionPeriod))
	out := mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	assert.NotContains(t, out, "ERROR")

	// Every setting changes in place.
	writeConfig(t, dir, fmt.Sprintf(rdsConfig, endpoint, "db.t3.small", `allocatedStorage = 50
      backupRetentionPeriod = 14
      multiAz = true
      deletionProtection = true
      tags { ["team"] = "data"; ["tier"] = "gold" }`))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "aws:RDS.Instance.db will be updated in-place")
	assert.NotContains(t, out, "will be replaced")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	db = instance()
	assert.Equal(t, "db.t3.small", aws.ToString(db.DBInstanceClass))
	assert.EqualValues(t, 50, aws.ToInt32(db.AllocatedStorage))
	assert.EqualValues(t, 14, aws.ToInt32(db.BackupRetentionPeriod))
	assert.True(t, aws.ToBool(db.MultiAZ))
	assert.True(t, aws.ToBool(db.DeletionProtection))
	assert.Len(t, db.TagList, 2)
	out = mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// A class changed outside Picklr is drift, and apply restores it.
	_, err = rdsc.ModifyDBInstance(ctx, &rds.ModifyDBInstanceInput{DBInstanceIdentifier: aws.String("picklr-rds-db"),
		DBInstanceClass: aws.String("db.t3.large"), ApplyImmediately: aws.Bool(true)})
	require.NoError(t, err)
	out = mustRun(t, dir, "refresh")
	assert.Contains(t, out, "aws:RDS.Instance.db: DRIFTED")
	assert.Contains(t, out, "instance_class")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	assert.Equal(t, "db.t3.small", aws.ToString(instance().DBInstanceClass))

	// Dropping deletion protection lets the instance be destroyed.
	writeConfig(t, dir, fmt.Sprintf(rdsConfig, endpoint, "db.t3.small", `allocatedStorage = 50`))
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	assert.False(t, aws.ToBool(instance().DeletionProtection))
	out = mustRun(t, dir, "destroy", "--auto-approve")
	assert.Contains(t, out, "1 resources destroyed")
}
