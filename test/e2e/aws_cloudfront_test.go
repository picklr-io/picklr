package e2e

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/cloudfront"
	"github.com/aws/aws-sdk-go-v2/service/cloudfront/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// cloudfrontConfig is a CloudFront distribution: %[1]s is the emulator
// endpoint, %[2]t whether it is enabled, %[3]s its price class, %[4]s any
// extra origin and %[5]s any path cache behaviors.
const cloudfrontConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/CloudFront.pkl"

aws {
  region = "us-east-1"
  endpoint = "%[1]s"
  accessKey = "test"
  secretKey = "test"

  distributions {
    new CloudFront.Distribution {
      name = "cdn"
      enabled = %[2]t
      priceClass = "%[3]s"
      origins {
        new CloudFront.Origin { domainName = "app.example.com"; originId = "app" }
        %[4]s
      }
      defaultCacheBehavior { targetOriginId = "app" }
      %[5]s
    }
  }
}
`

const cloudfrontAssetsOrigin = `new CloudFront.Origin { domainName = "assets.example.com"; originId = "assets" }`

const cloudfrontAssetsBehavior = `orderedCacheBehaviors {
        new CloudFront.OrderedCacheBehavior {
          pathPattern = "/static/*"
          targetOriginId = "assets"
          viewerProtocolPolicy = "redirect-to-https"
        }
      }`

// TestCloudFrontDistribution_AWS changes a distribution's settings, origins
// and cache behaviors in place and checks changes made outside Picklr are
// drift that apply undoes.
func TestCloudFrontDistribution_AWS(t *testing.T) {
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
	cf := cloudfront.NewFromConfig(cfg)
	distribution := func() (string, *cloudfront.GetDistributionConfigOutput) {
		list, err := cf.ListDistributions(ctx, &cloudfront.ListDistributionsInput{})
		require.NoError(t, err)
		require.Len(t, list.DistributionList.Items, 1)
		id := aws.ToString(list.DistributionList.Items[0].Id)
		out, err := cf.GetDistributionConfig(ctx, &cloudfront.GetDistributionConfigInput{Id: &id})
		require.NoError(t, err)
		return id, out
	}

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(cloudfrontConfig, endpoint, true, "PriceClass_100", "", ""))
	mustRun(t, dir, "apply", "--auto-approve")
	t.Cleanup(func() { _, _ = run(t, dir, "destroy", "--auto-approve") })
	id, current := distribution()
	assert.Equal(t, types.PriceClassPriceClass100, current.DistributionConfig.PriceClass)
	out := mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	assert.NotContains(t, out, "ERROR")

	// Price class, enabled flag, a new origin and a path behavior change in place.
	writeConfig(t, dir, fmt.Sprintf(cloudfrontConfig, endpoint, false, "PriceClass_All", cloudfrontAssetsOrigin, cloudfrontAssetsBehavior))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "aws:CloudFront.Distribution.cdn will be updated in-place")
	assert.NotContains(t, out, "will be replaced")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	newID, current := distribution()
	assert.Equal(t, id, newID)
	c := current.DistributionConfig
	assert.Equal(t, types.PriceClassPriceClassAll, c.PriceClass)
	assert.False(t, aws.ToBool(c.Enabled))
	assert.Len(t, c.Origins.Items, 2)
	require.Len(t, c.CacheBehaviors.Items, 1)
	assert.Equal(t, "/static/*", aws.ToString(c.CacheBehaviors.Items[0].PathPattern))
	out = mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// A price class changed outside Picklr is drift, and apply restores it.
	c.PriceClass = types.PriceClassPriceClass200
	_, err = cf.UpdateDistribution(ctx, &cloudfront.UpdateDistributionInput{Id: &id, IfMatch: current.ETag, DistributionConfig: c})
	require.NoError(t, err)
	out = mustRun(t, dir, "refresh")
	assert.Contains(t, out, "aws:CloudFront.Distribution.cdn: DRIFTED")
	assert.Contains(t, out, "price_class")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	_, current = distribution()
	assert.Equal(t, types.PriceClassPriceClassAll, current.DistributionConfig.PriceClass)

	out = mustRun(t, dir, "destroy", "--auto-approve")
	assert.NotContains(t, out, "ERROR")
	list, err := cf.ListDistributions(ctx, &cloudfront.ListDistributionsInput{})
	require.NoError(t, err)
	assert.Empty(t, list.DistributionList.Items)
}
