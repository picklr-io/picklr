package e2e

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/opensearch"
	"github.com/aws/aws-sdk-go-v2/service/opensearch/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// openSearchConfig is an OpenSearch domain: %[1]s is the emulator endpoint,
// %[2]d its instance count and %[3]d its volume size.
const openSearchConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/OpenSearch.pkl"

aws {
  region = "us-east-1"
  endpoint = "%[1]s"
  accessKey = "test"
  secretKey = "test"

  openSearchDomains {
    new OpenSearch.Domain {
      name = "search"
      domainName = "search"
      engineVersion = "OpenSearch_2.11"
      clusterConfig {
        ["instanceType"] = "t3.small.search"
        ["instanceCount"] = %[2]d
      }
      ebsOptions {
        ["ebsEnabled"] = true
        ["volumeType"] = "gp3"
        ["volumeSize"] = %[3]d
      }
    }
  }
}
`

// TestOpenSearchDomain_AWS scales a domain and grows its storage in place and
// checks changes made outside Picklr are drift that apply undoes.
func TestOpenSearchDomain_AWS(t *testing.T) {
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
	osc := opensearch.NewFromConfig(cfg)
	domain := func() *types.DomainStatus {
		out, err := osc.DescribeDomain(ctx, &opensearch.DescribeDomainInput{DomainName: aws.String("search")})
		require.NoError(t, err)
		return out.DomainStatus
	}

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(openSearchConfig, endpoint, 1, 10))
	mustRun(t, dir, "apply", "--auto-approve")
	t.Cleanup(func() { _, _ = run(t, dir, "destroy", "--auto-approve") })
	id := aws.ToString(domain().DomainId)
	out := mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	assert.NotContains(t, out, "ERROR")

	// More nodes and bigger volumes change in place.
	writeConfig(t, dir, fmt.Sprintf(openSearchConfig, endpoint, 3, 20))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "aws:OpenSearch.Domain.search will be updated in-place")
	assert.NotContains(t, out, "will be replaced")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	d := domain()
	assert.Equal(t, id, aws.ToString(d.DomainId))
	assert.Equal(t, int32(3), aws.ToInt32(d.ClusterConfig.InstanceCount))
	assert.Equal(t, types.OpenSearchPartitionInstanceType("t3.small.search"), d.ClusterConfig.InstanceType)
	assert.Equal(t, int32(20), aws.ToInt32(d.EBSOptions.VolumeSize))
	out = mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// A node count changed outside Picklr is drift, and apply restores it.
	cluster := *d.ClusterConfig
	cluster.InstanceCount = aws.Int32(5)
	_, err = osc.UpdateDomainConfig(ctx, &opensearch.UpdateDomainConfigInput{DomainName: aws.String("search"), ClusterConfig: &cluster})
	require.NoError(t, err)
	out = mustRun(t, dir, "refresh")
	assert.Contains(t, out, "aws:OpenSearch.Domain.search: DRIFTED")
	assert.Contains(t, out, "cluster_config")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	assert.Equal(t, int32(3), aws.ToInt32(domain().ClusterConfig.InstanceCount))
}
