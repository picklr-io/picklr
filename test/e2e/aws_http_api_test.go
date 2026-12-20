package e2e

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/apigatewayv2"
	"github.com/aws/aws-sdk-go-v2/service/apigatewayv2/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// httpAPIConfig is an HTTP API: %[1]s is the emulator endpoint, %[2]s its
// name, %[3]s its description and %[4]s its CORS configuration.
const httpAPIConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/APIGatewayV2.pkl"

aws {
  region = "us-east-1"
  endpoint = "%[1]s"
  accessKey = "test"
  secretKey = "test"

  apiV2s {
    new APIGatewayV2.Api {
      name = "public"
      apiName = "%[2]s"
      description = "%[3]s"
      %[4]s
    }
  }
}
`

// TestHTTPAPI_AWS changes an HTTP API's name, description and CORS settings
// in place and checks changes made outside Picklr are drift that apply
// undoes.
func TestHTTPAPI_AWS(t *testing.T) {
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
	gw := apigatewayv2.NewFromConfig(cfg)
	api := func() *apigatewayv2.GetApiOutput {
		list, err := gw.GetApis(ctx, &apigatewayv2.GetApisInput{})
		require.NoError(t, err)
		require.Len(t, list.Items, 1)
		out, err := gw.GetApi(ctx, &apigatewayv2.GetApiInput{ApiId: list.Items[0].ApiId})
		require.NoError(t, err)
		return out
	}
	const cors = `corsConfiguration {
        allowOrigins { "https://app.example.com" }
        allowMethods { "GET"; "POST" }
        maxAge = 300
      }`

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(httpAPIConfig, endpoint, "public", "Public API", ""))
	mustRun(t, dir, "apply", "--auto-approve")
	t.Cleanup(func() { _, _ = run(t, dir, "destroy", "--auto-approve") })
	id := aws.ToString(api().ApiId)
	out := mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	assert.NotContains(t, out, "ERROR")

	// Name, description and CORS change in place.
	writeConfig(t, dir, fmt.Sprintf(httpAPIConfig, endpoint, "public-v2", "Public API v2", cors))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "aws:APIGatewayV2.Api.public will be updated in-place")
	assert.NotContains(t, out, "will be replaced")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	a := api()
	assert.Equal(t, id, aws.ToString(a.ApiId))
	assert.Equal(t, "public-v2", aws.ToString(a.Name))
	assert.Equal(t, "Public API v2", aws.ToString(a.Description))
	require.NotNil(t, a.CorsConfiguration)
	assert.Equal(t, []string{"https://app.example.com"}, a.CorsConfiguration.AllowOrigins)
	out = mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// CORS changed outside Picklr is drift, and apply restores it.
	_, err = gw.UpdateApi(ctx, &apigatewayv2.UpdateApiInput{ApiId: &id,
		CorsConfiguration: &types.Cors{AllowOrigins: []string{"*"}}})
	require.NoError(t, err)
	out = mustRun(t, dir, "refresh")
	assert.Contains(t, out, "aws:APIGatewayV2.Api.public: DRIFTED")
	assert.Contains(t, out, "cors_configuration")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	assert.Equal(t, []string{"https://app.example.com"}, api().CorsConfiguration.AllowOrigins)

	// Removing the CORS configuration deletes it.
	writeConfig(t, dir, fmt.Sprintf(httpAPIConfig, endpoint, "public-v2", "Public API v2", ""))
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	assert.Nil(t, api().CorsConfiguration)
}
