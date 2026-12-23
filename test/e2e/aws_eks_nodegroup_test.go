package e2e

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/eks"
	ekstypes "github.com/aws/aws-sdk-go-v2/service/eks/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// eksNodeGroupConfig is an EKS cluster with a node group: %[1]s is the
// emulator endpoint and %[2]s the node group's scaling and labels.
const eksNodeGroupConfig = `amends "picklr:/Config.pkl"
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
    }
  }
  eksNodeGroups {
    new EKS.NodeGroup {
      name = "workers"
      nodeGroupName = "workers"
      clusterName = "ptr://aws:EKS.Cluster/main/name"
      nodeRoleArn = "ptr://aws:IAM.Role/eks/arn"
      subnetIds { "ptr://aws:EC2.Subnet/a/id" }
      %[2]s
    }
  }
}
`

// TestEKSNodeGroup_AWS changes a node group's scaling and labels in place,
// and checks changes made outside Picklr are drift that apply undoes.
func TestEKSNodeGroup_AWS(t *testing.T) {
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
	nodegroup := func() *ekstypes.Nodegroup {
		out, err := client.DescribeNodegroup(ctx, &eks.DescribeNodegroupInput{ClusterName: aws.String("main"), NodegroupName: aws.String("workers")})
		require.NoError(t, err)
		return out.Nodegroup
	}

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(eksNodeGroupConfig, endpoint, `scalingConfig { desiredSize = 2; maxSize = 3; minSize = 1 }
      labels { ["team"] = "web"; ["tier"] = "frontend" }`))
	mustRun(t, dir, "apply", "--auto-approve")
	t.Cleanup(func() { _, _ = run(t, dir, "destroy", "--auto-approve") })
	arn := aws.ToString(nodegroup().NodegroupArn)
	out := mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	assert.NotContains(t, out, "ERROR")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// New sizes, a changed label, a removed one and a new one update the
	// node group in place.
	writeConfig(t, dir, fmt.Sprintf(eksNodeGroupConfig, endpoint, `scalingConfig { desiredSize = 4; maxSize = 6; minSize = 2 }
      labels { ["team"] = "shop"; ["env"] = "prod" }`))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "aws:EKS.NodeGroup.workers will be updated in-place")
	assert.NotContains(t, out, "will be replaced")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	ng := nodegroup()
	assert.Equal(t, arn, aws.ToString(ng.NodegroupArn), "same node group")
	assert.Equal(t, int32(4), aws.ToInt32(ng.ScalingConfig.DesiredSize))
	assert.Equal(t, int32(6), aws.ToInt32(ng.ScalingConfig.MaxSize))
	assert.Equal(t, int32(2), aws.ToInt32(ng.ScalingConfig.MinSize))
	assert.Equal(t, map[string]string{"team": "shop", "env": "prod"}, ng.Labels)
	out = mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// Changes made outside Picklr are drift, and apply restores them.
	_, err = client.UpdateNodegroupConfig(ctx, &eks.UpdateNodegroupConfigInput{ClusterName: aws.String("main"), NodegroupName: aws.String("workers"),
		ScalingConfig: &ekstypes.NodegroupScalingConfig{DesiredSize: aws.Int32(1), MaxSize: aws.Int32(6), MinSize: aws.Int32(1)},
		Labels:        &ekstypes.UpdateLabelsPayload{AddOrUpdateLabels: map[string]string{"debug": "true"}}})
	require.NoError(t, err)
	out = mustRun(t, dir, "refresh")
	assert.Contains(t, out, "aws:EKS.NodeGroup.workers: DRIFTED")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	ng = nodegroup()
	assert.Equal(t, int32(4), aws.ToInt32(ng.ScalingConfig.DesiredSize))
	assert.Equal(t, map[string]string{"team": "shop", "env": "prod"}, ng.Labels)
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")
}
