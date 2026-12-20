package e2e

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/redshift"
	"github.com/aws/aws-sdk-go-v2/service/redshift/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// redshiftConfig is a Redshift cluster: %[1]s is the emulator endpoint,
// %[2]s its node type and %[3]d its node count.
const redshiftConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/Redshift.pkl"

aws {
  region = "us-east-1"
  endpoint = "%[1]s"
  accessKey = "test"
  secretKey = "test"

  redshiftClusters {
    new Redshift.Cluster {
      name = "warehouse"
      clusterIdentifier = "warehouse"
      nodeType = "%[2]s"
      clusterType = "multi-node"
      numberOfNodes = %[3]d
      masterUsername = "admin"
      masterUserPassword = "Passw0rd1"
    }
  }
}
`

// TestRedshiftCluster_AWS resizes a cluster in place and checks a resize made
// outside Picklr is drift that apply undoes.
func TestRedshiftCluster_AWS(t *testing.T) {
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
	rs := redshift.NewFromConfig(cfg)
	cluster := func() types.Cluster {
		out, err := rs.DescribeClusters(ctx, &redshift.DescribeClustersInput{ClusterIdentifier: aws.String("warehouse")})
		require.NoError(t, err)
		require.Len(t, out.Clusters, 1)
		return out.Clusters[0]
	}

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(redshiftConfig, endpoint, "dc2.large", 2))
	mustRun(t, dir, "apply", "--auto-approve")
	t.Cleanup(func() { _, _ = run(t, dir, "destroy", "--auto-approve") })
	created := aws.ToTime(cluster().ClusterCreateTime)
	out := mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	assert.NotContains(t, out, "ERROR")

	// A new node type and count resize the cluster in place.
	writeConfig(t, dir, fmt.Sprintf(redshiftConfig, endpoint, "ra3.xlplus", 4))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "aws:Redshift.Cluster.warehouse will be updated in-place")
	assert.NotContains(t, out, "will be replaced")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	c := cluster()
	assert.Equal(t, created, aws.ToTime(c.ClusterCreateTime), "same cluster")
	assert.Equal(t, "ra3.xlplus", aws.ToString(c.NodeType))
	assert.Equal(t, int32(4), aws.ToInt32(c.NumberOfNodes))
	out = mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// A resize outside Picklr is drift, and apply restores the configured size.
	_, err = rs.ModifyCluster(ctx, &redshift.ModifyClusterInput{ClusterIdentifier: aws.String("warehouse"), NumberOfNodes: aws.Int32(6)})
	require.NoError(t, err)
	out = mustRun(t, dir, "refresh")
	assert.Contains(t, out, "aws:Redshift.Cluster.warehouse: DRIFTED")
	assert.Contains(t, out, "number_of_nodes")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	assert.Equal(t, int32(4), aws.ToInt32(cluster().NumberOfNodes))
}
