package e2e

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/apigateway"
	apigatewaytypes "github.com/aws/aws-sdk-go-v2/service/apigateway/types"
	"github.com/aws/aws-sdk-go-v2/service/glue"
	gluetypes "github.com/aws/aws-sdk-go-v2/service/glue/types"
	"github.com/aws/aws-sdk-go-v2/service/route53"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// apiZoneGlueConfig is a REST API, a hosted zone and a Glue database: %[1]s
// is the emulator endpoint and %[2]s the descriptions and comment.
const apiZoneGlueConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/APIGateway.pkl"
import "picklr:/aws/Route53.pkl"
import "picklr:/aws/Glue.pkl"

aws {
  region = "us-east-1"
  endpoint = "%[1]s"
  accessKey = "test"
  secretKey = "test"

  restApis {
    new APIGateway.RestApi { name = "orders"; description = "%[2]s API" }
  }
  hostedZones {
    new Route53.HostedZone { name = "example.com"; comment = "%[2]s zone" }
  }
  catalogDatabases {
    new Glue.CatalogDatabase { name = "events"; description = "%[2]s data"; locationUri = "s3://%[3]s/events" }
  }
}
`

// TestApiZoneGlue_AWS changes a REST API's description, a hosted zone's
// comment and a Glue database's description and location in place, and
// checks changes made outside Picklr are drift that apply undoes.
func TestApiZoneGlue_AWS(t *testing.T) {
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
	apis := apigateway.NewFromConfig(cfg)
	r53 := route53.NewFromConfig(cfg)
	glueClient := glue.NewFromConfig(cfg)
	api := func() (string, string) {
		out, err := apis.GetRestApis(ctx, &apigateway.GetRestApisInput{})
		require.NoError(t, err)
		require.Len(t, out.Items, 1)
		return aws.ToString(out.Items[0].Id), aws.ToString(out.Items[0].Description)
	}
	zone := func() (string, string) {
		out, err := r53.ListHostedZones(ctx, &route53.ListHostedZonesInput{})
		require.NoError(t, err)
		require.Len(t, out.HostedZones, 1)
		z := out.HostedZones[0]
		return aws.ToString(z.Id), aws.ToString(z.Config.Comment)
	}
	database := func() (string, string) {
		out, err := glueClient.GetDatabase(ctx, &glue.GetDatabaseInput{Name: aws.String("events")})
		require.NoError(t, err)
		return aws.ToString(out.Database.Description), aws.ToString(out.Database.LocationUri)
	}

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(apiZoneGlueConfig, endpoint, "Orders", "raw"))
	mustRun(t, dir, "apply", "--auto-approve")
	t.Cleanup(func() { _, _ = run(t, dir, "destroy", "--auto-approve") })
	apiID, _ := api()
	zoneID, comment := zone()
	assert.Equal(t, "Orders zone", comment)
	out := mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	assert.NotContains(t, out, "ERROR")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// New descriptions, comment and location change all three in place.
	writeConfig(t, dir, fmt.Sprintf(apiZoneGlueConfig, endpoint, "Shop", "curated"))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "aws:APIGateway.RestApi.orders will be updated in-place")
	assert.Contains(t, out, "aws:Route53.HostedZone.example.com will be updated in-place")
	assert.Contains(t, out, "aws:Glue.CatalogDatabase.events will be updated in-place")
	assert.NotContains(t, out, "will be replaced")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 3 changed, 0 destroyed")
	id, desc := api()
	assert.Equal(t, apiID, id, "same REST API")
	assert.Equal(t, "Shop API", desc)
	id, comment = zone()
	assert.Equal(t, zoneID, id, "same hosted zone")
	assert.Equal(t, "Shop zone", comment)
	desc, location := database()
	assert.Equal(t, "Shop data", desc)
	assert.Equal(t, "s3://curated/events", location)
	out = mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// Changes made outside Picklr are drift, and apply restores them.
	_, err = apis.UpdateRestApi(ctx, &apigateway.UpdateRestApiInput{RestApiId: &apiID,
		PatchOperations: []apigatewaytypes.PatchOperation{{Op: apigatewaytypes.OpReplace,
			Path: aws.String("/description"), Value: aws.String("changed")}}})
	require.NoError(t, err)
	_, err = r53.UpdateHostedZoneComment(ctx, &route53.UpdateHostedZoneCommentInput{Id: &zoneID, Comment: aws.String("changed")})
	require.NoError(t, err)
	_, err = glueClient.UpdateDatabase(ctx, &glue.UpdateDatabaseInput{Name: aws.String("events"),
		DatabaseInput: &gluetypes.DatabaseInput{Name: aws.String("events"), Description: aws.String("changed"),
			LocationUri: aws.String("s3://curated/events")}})
	require.NoError(t, err)
	out = mustRun(t, dir, "refresh")
	assert.Contains(t, out, "aws:APIGateway.RestApi.orders: DRIFTED")
	assert.Contains(t, out, "aws:Route53.HostedZone.example.com: DRIFTED")
	assert.Contains(t, out, "aws:Glue.CatalogDatabase.events: DRIFTED")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 3 changed, 0 destroyed")
	_, desc = api()
	assert.Equal(t, "Shop API", desc)
	_, comment = zone()
	assert.Equal(t, "Shop zone", comment)
	desc, _ = database()
	assert.Equal(t, "Shop data", desc)
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")
}
