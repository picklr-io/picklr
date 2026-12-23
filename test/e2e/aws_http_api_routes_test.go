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
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// httpAPIRoutesConfig is an HTTP API with two integrations and a route:
// %[1]s is the emulator endpoint, %[2]s the orders integration's settings
// and %[3]s the route's settings.
const httpAPIRoutesConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/APIGatewayV2.pkl"

aws {
  region = "us-east-1"
  endpoint = "%[1]s"
  accessKey = "test"
  secretKey = "test"

  apiV2s {
    new APIGatewayV2.Api { name = "shop"; apiName = "shop" }
  }
  integrationsV2 {
    new APIGatewayV2.Integration {
      name = "orders"
      apiId = "ptr://aws:APIGatewayV2.Api/shop/apiId"
      integrationType = "HTTP_PROXY"
      integrationMethod = "GET"
      payloadFormatVersion = "1.0"
      %[2]s
    }
    new APIGatewayV2.Integration {
      name = "legacy"
      apiId = "ptr://aws:APIGatewayV2.Api/shop/apiId"
      integrationType = "HTTP_PROXY"
      integrationMethod = "GET"
      integrationUri = "https://legacy.example.com"
      payloadFormatVersion = "1.0"
    }
  }
  routesV2 {
    new APIGatewayV2.Route {
      name = "orders"
      apiId = "ptr://aws:APIGatewayV2.Api/shop/apiId"
      %[3]s
    }
  }
}
`

// TestHTTPAPIRoutes_AWS changes an HTTP API route's key, integration and
// authorization and an integration's URI and timeout in place, and checks
// changes made outside Picklr are drift that apply undoes, although the
// route's integration is a reference.
func TestHTTPAPIRoutes_AWS(t *testing.T) {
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
	client := apigatewayv2.NewFromConfig(cfg)
	apiID := func() string {
		out, err := client.GetApis(ctx, &apigatewayv2.GetApisInput{})
		require.NoError(t, err)
		require.Len(t, out.Items, 1)
		return aws.ToString(out.Items[0].ApiId)
	}
	// integrations returns the API's integration IDs by URI.
	integrations := func(api string) map[string]string {
		out, err := client.GetIntegrations(ctx, &apigatewayv2.GetIntegrationsInput{ApiId: &api})
		require.NoError(t, err)
		m := map[string]string{}
		for _, i := range out.Items {
			m[aws.ToString(i.IntegrationUri)] = aws.ToString(i.IntegrationId)
		}
		return m
	}
	route := func(api string) (string, string, string, string) {
		out, err := client.GetRoutes(ctx, &apigatewayv2.GetRoutesInput{ApiId: &api})
		require.NoError(t, err)
		require.Len(t, out.Items, 1)
		r := out.Items[0]
		return aws.ToString(r.RouteId), aws.ToString(r.RouteKey), aws.ToString(r.Target), string(r.AuthorizationType)
	}

	const (
		ordersV1 = `integrationUri = "https://orders.example.com/v1"`
		ordersV2 = `integrationUri = "https://orders.example.com/v2"
      timeoutInMillis = 10000`
		toOrders = `routeKey = "GET /orders"
      integrationId = "ptr://aws:APIGatewayV2.Integration/orders/integrationId"`
		toLegacy = `routeKey = "GET /orders/{id}"
      integrationId = "ptr://aws:APIGatewayV2.Integration/legacy/integrationId"
      authorizationType = "AWS_IAM"`
	)
	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(httpAPIRoutesConfig, endpoint, ordersV1, toOrders))
	mustRun(t, dir, "apply", "--auto-approve")
	t.Cleanup(func() { _, _ = run(t, dir, "destroy", "--auto-approve") })
	api := apiID()
	ids := integrations(api)
	routeID, key, target, _ := route(api)
	assert.Equal(t, "GET /orders", key)
	assert.Equal(t, "integrations/"+ids["https://orders.example.com/v1"], target)
	out := mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	assert.NotContains(t, out, "ERROR")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// A new URI and timeout, and a new route key, integration and
	// authorization, change the integration and route in place.
	writeConfig(t, dir, fmt.Sprintf(httpAPIRoutesConfig, endpoint, ordersV2, toLegacy))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "aws:APIGatewayV2.Integration.orders will be updated in-place")
	assert.Contains(t, out, "aws:APIGatewayV2.Route.orders will be updated in-place")
	assert.NotContains(t, out, "will be replaced")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 2 changed, 0 destroyed")
	ordersID := ids["https://orders.example.com/v1"]
	ids = integrations(api)
	assert.Equal(t, ordersID, ids["https://orders.example.com/v2"], "same integration")
	id, key, target, auth := route(api)
	assert.Equal(t, routeID, id, "same route")
	assert.Equal(t, "GET /orders/{id}", key)
	assert.Equal(t, "integrations/"+ids["https://legacy.example.com"], target)
	assert.Equal(t, "AWS_IAM", auth)
	out = mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// Changes made outside Picklr are drift, and apply restores them.
	_, err = client.UpdateRoute(ctx, &apigatewayv2.UpdateRouteInput{ApiId: &api, RouteId: &routeID,
		Target: aws.String("integrations/" + ordersID)})
	require.NoError(t, err)
	_, err = client.UpdateIntegration(ctx, &apigatewayv2.UpdateIntegrationInput{ApiId: &api, IntegrationId: &ordersID,
		IntegrationUri: aws.String("https://changed.example.com")})
	require.NoError(t, err)
	out = mustRun(t, dir, "refresh")
	assert.Contains(t, out, "aws:APIGatewayV2.Route.orders: DRIFTED")
	assert.Contains(t, out, "aws:APIGatewayV2.Integration.orders: DRIFTED")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 2 changed, 0 destroyed")
	_, _, target, _ = route(api)
	assert.Equal(t, "integrations/"+ids["https://legacy.example.com"], target)
	assert.Equal(t, ordersID, integrations(api)["https://orders.example.com/v2"])
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")
}
