package e2e

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/appconfig"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// appConfigConfig is an AppConfig application with a configuration profile:
// %[1]s is the emulator endpoint, %[2]s the application's description, %[3]s
// the profile's description and %[4]s its retrieval role.
const appConfigConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/AppConfig.pkl"
import "picklr:/aws/IAM.pkl"

aws {
  region = "us-east-1"
  endpoint = "%[1]s"
  accessKey = "test"
  secretKey = "test"

  roles {
    for (r in List("reader", "auditor")) {
      new IAM.Role {
        name = r
        assumeRolePolicy = #"{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":{"Service":"appconfig.amazonaws.com"},"Action":"sts:AssumeRole"}]}"#
      }
    }
  }
  appConfigApplications {
    new AppConfig.Application { name = "shop"; description = "%[2]s" }
  }
  appConfigProfiles {
    new AppConfig.ConfigurationProfile {
      name = "flags"
      applicationId = "ptr://aws:AppConfig.Application/shop/id"
      locationUri = "hosted"
      description = "%[3]s"
      retrievalRoleArn = "ptr://aws:IAM.Role/%[4]s/arn"
    }
  }
}
`

// TestAppConfig_AWS changes an application's and a profile's settings in
// place, and checks changes made outside Picklr are drift that apply undoes.
func TestAppConfig_AWS(t *testing.T) {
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
	client := appconfig.NewFromConfig(cfg)
	// Moto can't list AppConfig applications, so the IDs come from state.
	ids := func(dir string) (string, string) {
		data, err := os.ReadFile(filepath.Join(dir, ".picklr", "state.pkl"))
		require.NoError(t, err)
		id := func(typ, name string) string {
			m := regexp.MustCompile(`(?s)type = "` + regexp.QuoteMeta(typ) + `"\s+name = "` + name + `".*?\["id"\] = "([^"]+)"`).FindSubmatch(data)
			require.NotNil(t, m, "no %s %s in state", typ, name)
			return string(m[1])
		}
		return id("aws:AppConfig.Application", "shop"), id("aws:AppConfig.ConfigurationProfile", "flags")
	}
	appDescription := func(app string) string {
		out, err := client.GetApplication(ctx, &appconfig.GetApplicationInput{ApplicationId: aws.String(app)})
		require.NoError(t, err)
		return aws.ToString(out.Description)
	}
	profile := func(app, id string) *appconfig.GetConfigurationProfileOutput {
		out, err := client.GetConfigurationProfile(ctx, &appconfig.GetConfigurationProfileInput{ApplicationId: aws.String(app), ConfigurationProfileId: aws.String(id)})
		require.NoError(t, err)
		return out
	}

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(appConfigConfig, endpoint, "Storefront", "Feature flags", "reader"))
	mustRun(t, dir, "apply", "--auto-approve")
	t.Cleanup(func() { _, _ = run(t, dir, "destroy", "--auto-approve") })
	app, id := ids(dir)
	out := mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	assert.NotContains(t, out, "ERROR")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// New descriptions and a new retrieval role update both in place.
	writeConfig(t, dir, fmt.Sprintf(appConfigConfig, endpoint, "Online store", "Release flags", "auditor"))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "aws:AppConfig.Application.shop will be updated in-place")
	assert.Contains(t, out, "aws:AppConfig.ConfigurationProfile.flags will be updated in-place")
	assert.NotContains(t, out, "will be replaced")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 2 changed, 0 destroyed")
	gotApp, gotID := ids(dir)
	assert.Equal(t, app, gotApp, "same application")
	assert.Equal(t, id, gotID, "same profile")
	assert.Equal(t, "Online store", appDescription(app))
	pr := profile(app, id)
	assert.Equal(t, "Release flags", aws.ToString(pr.Description))
	assert.True(t, strings.HasSuffix(aws.ToString(pr.RetrievalRoleArn), "role/auditor"), aws.ToString(pr.RetrievalRoleArn))
	out = mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// Changes made outside Picklr are drift, and apply restores them.
	_, err = client.UpdateApplication(ctx, &appconfig.UpdateApplicationInput{ApplicationId: aws.String(app), Description: aws.String("edited")})
	require.NoError(t, err)
	_, err = client.UpdateConfigurationProfile(ctx, &appconfig.UpdateConfigurationProfileInput{ApplicationId: aws.String(app), ConfigurationProfileId: aws.String(id), Description: aws.String("edited")})
	require.NoError(t, err)
	out = mustRun(t, dir, "refresh")
	assert.Contains(t, out, "aws:AppConfig.Application.shop: DRIFTED")
	assert.Contains(t, out, "aws:AppConfig.ConfigurationProfile.flags: DRIFTED")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 2 changed, 0 destroyed")
	assert.Equal(t, "Online store", appDescription(app))
	assert.Equal(t, "Release flags", aws.ToString(profile(app, id).Description))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")
}
