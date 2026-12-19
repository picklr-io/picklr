package e2e

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ssmSecretsConfig is a parameter, a secret and a secret version: %[1]s is the
// emulator endpoint, %[2]s the parameter's value, %[3]s its other settings,
// %[4]s the secret's description and %[5]s the secret's value.
const ssmSecretsConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/SSM.pkl"
import "picklr:/aws/SecretsManager.pkl"

aws {
  region = "us-east-1"
  endpoint = "%[1]s"
  accessKey = "test"
  secretKey = "test"

  ssmParameters {
    new SSM.Parameter {
      name = "flag"
      parameterName = "/picklr/flag"
      value = "%[2]s"
      %[3]s
    }
  }
  secrets {
    new SecretsManager.Secret { name = "db"; description = "%[4]s" }
  }
  secretVersions {
    new SecretsManager.SecretVersion {
      name = "db-v"
      secretId = "ptr://aws:SecretsManager.Secret/db/arn"
      secretString = "%[5]s"
    }
  }
}
`

// TestSSMAndSecrets_AWS changes a parameter's value, description and tags, a
// secret's description and its value in place, and checks a parameter changed
// outside Picklr is drift that apply undoes.
func TestSSMAndSecrets_AWS(t *testing.T) {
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
	ssmc, sm := ssm.NewFromConfig(cfg), secretsmanager.NewFromConfig(cfg)
	param := func() string {
		out, err := ssmc.GetParameter(ctx, &ssm.GetParameterInput{Name: aws.String("/picklr/flag")})
		require.NoError(t, err)
		return aws.ToString(out.Parameter.Value)
	}
	paramTags := func() map[string]string {
		out, err := ssmc.ListTagsForResource(ctx, &ssm.ListTagsForResourceInput{ResourceType: "Parameter", ResourceId: aws.String("/picklr/flag")})
		require.NoError(t, err)
		tags := map[string]string{}
		for _, tg := range out.TagList {
			tags[aws.ToString(tg.Key)] = aws.ToString(tg.Value)
		}
		return tags
	}
	secret := func() (string, string) {
		d, err := sm.DescribeSecret(ctx, &secretsmanager.DescribeSecretInput{SecretId: aws.String("db")})
		require.NoError(t, err)
		v, err := sm.GetSecretValue(ctx, &secretsmanager.GetSecretValueInput{SecretId: aws.String("db")})
		require.NoError(t, err)
		return aws.ToString(d.Description), aws.ToString(v.SecretString)
	}

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(ssmSecretsConfig, endpoint, "off", `tags { ["team"] = "web" }`, "database", "pw-1"))
	mustRun(t, dir, "apply", "--auto-approve")
	t.Cleanup(func() { _, _ = run(t, dir, "destroy", "--auto-approve") })
	assert.Equal(t, "off", param())
	desc, value := secret()
	assert.Equal(t, "database", desc)
	assert.Equal(t, "pw-1", value)
	out := mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	assert.NotContains(t, out, "ERROR")

	// Values, descriptions and tags change in place.
	writeConfig(t, dir, fmt.Sprintf(ssmSecretsConfig, endpoint, "on", `description = "feature flag"
      tags { ["team"] = "platform" }`, "primary database", "pw-2"))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "aws:SSM.Parameter.flag will be updated in-place")
	assert.Contains(t, out, "aws:SecretsManager.Secret.db will be updated in-place")
	assert.Contains(t, out, "aws:SecretsManager.SecretVersion.db-v will be updated in-place")
	assert.NotContains(t, out, "will be replaced")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 3 changed, 0 destroyed")
	assert.Equal(t, "on", param())
	assert.Equal(t, map[string]string{"team": "platform"}, paramTags())
	desc, value = secret()
	assert.Equal(t, "primary database", desc)
	assert.Equal(t, "pw-2", value)
	out = mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// A tag-only change leaves the value alone.
	writeConfig(t, dir, fmt.Sprintf(ssmSecretsConfig, endpoint, "on", `description = "feature flag"
      tags { ["team"] = "platform"; ["env"] = "prod" }`, "primary database", "pw-2"))
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	assert.Equal(t, map[string]string{"team": "platform", "env": "prod"}, paramTags())

	// Changes made outside Picklr are drift, and apply undoes them.
	_, err = ssmc.PutParameter(ctx, &ssm.PutParameterInput{Name: aws.String("/picklr/flag"), Value: aws.String("tampered"), Overwrite: aws.Bool(true)})
	require.NoError(t, err)
	_, err = sm.UpdateSecret(ctx, &secretsmanager.UpdateSecretInput{SecretId: aws.String("db"), Description: aws.String("changed")})
	require.NoError(t, err)
	out = mustRun(t, dir, "refresh")
	assert.Contains(t, out, "aws:SSM.Parameter.flag: DRIFTED")
	assert.Contains(t, out, "aws:SecretsManager.Secret.db: DRIFTED")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 2 changed, 0 destroyed")
	assert.Equal(t, "on", param())
	desc, _ = secret()
	assert.Equal(t, "primary database", desc)
}
