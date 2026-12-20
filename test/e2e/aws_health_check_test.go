package e2e

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/route53"
	"github.com/aws/aws-sdk-go-v2/service/route53/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// healthCheckConfig is an HTTP health check: %[1]s is the emulator endpoint
// and %[2]s its settings.
const healthCheckConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/Route53.pkl"

aws {
  region = "us-east-1"
  endpoint = "%[1]s"
  accessKey = "test"
  secretKey = "test"

  healthChecks {
    new Route53.HealthCheck {
      name = "web"
      type = "HTTP"
      fullyQualifiedDomainName = "www.example.com"
      port = 80
      %[2]s
    }
  }
}
`

// TestHealthCheck_AWS changes a health check's path and threshold in place,
// checks a change made outside Picklr is drift that apply undoes, and checks
// a new type replaces it.
func TestHealthCheck_AWS(t *testing.T) {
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
	r53 := route53.NewFromConfig(cfg)
	check := func() types.HealthCheck {
		out, err := r53.ListHealthChecks(ctx, &route53.ListHealthChecksInput{})
		require.NoError(t, err)
		require.Len(t, out.HealthChecks, 1)
		return out.HealthChecks[0]
	}

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(healthCheckConfig, endpoint, `resourcePath = "/"`))
	mustRun(t, dir, "apply", "--auto-approve")
	t.Cleanup(func() { _, _ = run(t, dir, "destroy", "--auto-approve") })
	id := aws.ToString(check().Id)
	out := mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	assert.NotContains(t, out, "ERROR")

	// A new path and failure threshold change the health check in place.
	settings := `resourcePath = "/health"
      failureThreshold = 5`
	writeConfig(t, dir, fmt.Sprintf(healthCheckConfig, endpoint, settings))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "aws:Route53.HealthCheck.web will be updated in-place")
	assert.NotContains(t, out, "will be replaced")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	hc := check()
	assert.Equal(t, id, aws.ToString(hc.Id), "same health check")
	assert.Equal(t, "/health", aws.ToString(hc.HealthCheckConfig.ResourcePath))
	assert.Equal(t, int32(5), aws.ToInt32(hc.HealthCheckConfig.FailureThreshold))
	out = mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// A path changed outside Picklr is drift, and apply restores it.
	_, err = r53.UpdateHealthCheck(ctx, &route53.UpdateHealthCheckInput{HealthCheckId: aws.String(id), ResourcePath: aws.String("/other")})
	require.NoError(t, err)
	out = mustRun(t, dir, "refresh")
	assert.Contains(t, out, "aws:Route53.HealthCheck.web: DRIFTED")
	assert.Contains(t, out, "resource_path")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	assert.Equal(t, "/health", aws.ToString(check().HealthCheckConfig.ResourcePath))

	// The type can't change in place.
	writeConfig(t, dir, strings.Replace(fmt.Sprintf(healthCheckConfig, endpoint, settings), `type = "HTTP"`, `type = "HTTPS"`, 1))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "will be replaced")
}
