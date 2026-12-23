package e2e

import (
	"context"
	"fmt"
	"os"
	"slices"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/eks"
	ekstypes "github.com/aws/aws-sdk-go-v2/service/eks/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// eksClusterConfig is an EKS cluster: %[1]s is the emulator endpoint and
// %[2]s the cluster's endpoint access and logging settings.
const eksClusterConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/EC2.pkl"
import "picklr:/aws/EKS.pkl"
import "picklr:/aws/IAM.pkl"

aws {
  region = "us-east-1"
  endpoint = "%[1]s"
  accessKey = "test"
  secretKey = "test"

  vpcs {
    new EC2.Vpc { name = "main"; cidrBlock = "10.0.0.0/16" }
  }
  subnets {
    new EC2.Subnet { name = "a"; vpcId = "ptr://aws:EC2.Vpc/main/id"; cidrBlock = "10.0.1.0/24" }
  }
  roles {
    new IAM.Role {
      name = "eks"
      assumeRolePolicy = #"{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":{"Service":"eks.amazonaws.com"},"Action":"sts:AssumeRole"}]}"#
    }
  }
  eksClusters {
    new EKS.Cluster {
      name = "main"
      clusterName = "main"
      roleArn = "ptr://aws:IAM.Role/eks/arn"
      vpcConfig { subnetIds { "ptr://aws:EC2.Subnet/a/id" } }
      %[2]s
    }
  }
}
`

// enabledLogTypes lists the cluster's enabled control plane log types.
func enabledLogTypes(c *ekstypes.Cluster) []string {
	var enabled []string
	if c.Logging != nil {
		for _, s := range c.Logging.ClusterLogging {
			if aws.ToBool(s.Enabled) {
				for _, t := range s.Types {
					enabled = append(enabled, string(t))
				}
			}
		}
	}
	slices.Sort(enabled)
	return enabled
}

// TestEKSCluster_AWS changes a cluster's endpoint access and logging in
// place, and checks changes made outside Picklr are drift that apply undoes.
func TestEKSCluster_AWS(t *testing.T) {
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
	client := eks.NewFromConfig(cfg)
	cluster := func() *ekstypes.Cluster {
		out, err := client.DescribeCluster(ctx, &eks.DescribeClusterInput{Name: aws.String("main")})
		require.NoError(t, err)
		return out.Cluster
	}

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(eksClusterConfig, endpoint, `enabledLogTypes { "api" }`))
	mustRun(t, dir, "apply", "--auto-approve")
	t.Cleanup(func() { _, _ = run(t, dir, "destroy", "--auto-approve") })
	arn := aws.ToString(cluster().Arn)
	assert.Equal(t, []string{"api"}, enabledLogTypes(cluster()))
	out := mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	assert.NotContains(t, out, "ERROR")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// Endpoint access and log types update the cluster in place.
	writeConfig(t, dir, fmt.Sprintf(eksClusterConfig, endpoint, `endpointPrivateAccess = true
      enabledLogTypes { "audit"; "scheduler" }`))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "aws:EKS.Cluster.main will be updated in-place")
	assert.NotContains(t, out, "will be replaced")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	c := cluster()
	assert.Equal(t, arn, aws.ToString(c.Arn), "same cluster")
	assert.True(t, c.ResourcesVpcConfig.EndpointPrivateAccess)
	assert.Equal(t, []string{"audit", "scheduler"}, enabledLogTypes(c))
	out = mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// Changes made outside Picklr are drift, and apply restores them.
	_, err = client.UpdateClusterConfig(ctx, &eks.UpdateClusterConfigInput{Name: aws.String("main"),
		Logging: &ekstypes.Logging{ClusterLogging: []ekstypes.LogSetup{{Types: []ekstypes.LogType{ekstypes.LogTypeApi}, Enabled: aws.Bool(true)}}}})
	require.NoError(t, err)
	out = mustRun(t, dir, "refresh")
	assert.Contains(t, out, "aws:EKS.Cluster.main: DRIFTED")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	assert.Equal(t, []string{"audit", "scheduler"}, enabledLogTypes(cluster()))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")
}
