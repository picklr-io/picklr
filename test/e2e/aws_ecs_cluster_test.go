package e2e

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	ecstypes "github.com/aws/aws-sdk-go-v2/service/ecs/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ecsClusterConfig is an ECS cluster: %[1]s is the emulator endpoint and
// %[2]s its settings.
const ecsClusterConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/ECS.pkl"

aws {
  region = "us-east-1"
  endpoint = "%[1]s"
  accessKey = "test"
  secretKey = "test"

  clusters {
    new ECS.Cluster {
      name = "apps"
      clusterName = "apps"
      %[2]s
    }
  }
}
`

// TestECSCluster_AWS changes a cluster's Container Insights setting and
// capacity providers in place, and checks changes made outside Picklr are
// drift that apply undoes.
func TestECSCluster_AWS(t *testing.T) {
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
	client := ecs.NewFromConfig(cfg)
	cluster := func() ecstypes.Cluster {
		out, err := client.DescribeClusters(ctx, &ecs.DescribeClustersInput{Clusters: []string{"apps"}, Include: []ecstypes.ClusterField{ecstypes.ClusterFieldSettings}})
		require.NoError(t, err)
		require.Len(t, out.Clusters, 1)
		return out.Clusters[0]
	}
	insights := func(c ecstypes.Cluster) string {
		for _, s := range c.Settings {
			if s.Name == ecstypes.ClusterSettingNameContainerInsights {
				return aws.ToString(s.Value)
			}
		}
		return ""
	}

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(ecsClusterConfig, endpoint, `containerInsights = "enabled"
      capacityProviders { "FARGATE" }`))
	mustRun(t, dir, "apply", "--auto-approve")
	t.Cleanup(func() { _, _ = run(t, dir, "destroy", "--auto-approve") })
	c := cluster()
	arn := aws.ToString(c.ClusterArn)
	assert.Equal(t, "enabled", insights(c))
	assert.Equal(t, []string{"FARGATE"}, c.CapacityProviders)
	out := mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	assert.NotContains(t, out, "ERROR")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// New settings, providers and a default strategy update it in place.
	writeConfig(t, dir, fmt.Sprintf(ecsClusterConfig, endpoint, `containerInsights = "disabled"
      capacityProviders { "FARGATE"; "FARGATE_SPOT" }
      defaultCapacityProviderStrategy {
        new { capacityProvider = "FARGATE"; weight = 1; base = 1 }
        new { capacityProvider = "FARGATE_SPOT"; weight = 3 }
      }`))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "aws:ECS.Cluster.apps will be updated in-place")
	assert.NotContains(t, out, "will be replaced")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	c = cluster()
	assert.Equal(t, arn, aws.ToString(c.ClusterArn), "same cluster")
	assert.Equal(t, "disabled", insights(c))
	assert.ElementsMatch(t, []string{"FARGATE", "FARGATE_SPOT"}, c.CapacityProviders)
	require.Len(t, c.DefaultCapacityProviderStrategy, 2)
	out = mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// Changes made outside Picklr are drift, and apply restores them.
	_, err = client.UpdateCluster(ctx, &ecs.UpdateClusterInput{Cluster: aws.String("apps"),
		Settings: []ecstypes.ClusterSetting{{Name: ecstypes.ClusterSettingNameContainerInsights, Value: aws.String("enabled")}}})
	require.NoError(t, err)
	_, err = client.PutClusterCapacityProviders(ctx, &ecs.PutClusterCapacityProvidersInput{Cluster: aws.String("apps"),
		CapacityProviders: []string{"FARGATE"}, DefaultCapacityProviderStrategy: []ecstypes.CapacityProviderStrategyItem{}})
	require.NoError(t, err)
	out = mustRun(t, dir, "refresh")
	assert.Contains(t, out, "aws:ECS.Cluster.apps: DRIFTED")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	c = cluster()
	assert.Equal(t, "disabled", insights(c))
	assert.ElementsMatch(t, []string{"FARGATE", "FARGATE_SPOT"}, c.CapacityProviders)
	assert.Len(t, c.DefaultCapacityProviderStrategy, 2)
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")
}
