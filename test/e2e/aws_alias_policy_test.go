package e2e

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/kms"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// aliasPolicyConfig is two keys with an alias, and a secret with a resource
// policy: %[1]s is the emulator endpoint, %[2]s the key the alias points at
// and %[3]s the principal the policy allows.
const aliasPolicyConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/KMS.pkl"
import "picklr:/aws/SecretsManager.pkl"

aws {
  region = "us-east-1"
  endpoint = "%[1]s"
  accessKey = "test"
  secretKey = "test"

  keys {
    new KMS.Key { name = "blue"; description = "blue" }
    new KMS.Key { name = "green"; description = "green" }
  }
  aliases {
    new KMS.Alias {
      name = "app"
      aliasName = "alias/picklr-app"
      targetKeyId = "ptr://aws:KMS.Key/%[2]s/key_id"
    }
  }
  secrets {
    new SecretsManager.Secret { name = "picklr-db" }
  }
  secretPolicies {
    new SecretsManager.SecretPolicy {
      name = "db"
      secretId = "ptr://aws:SecretsManager.Secret/picklr-db/arn"
      resourcePolicy = #"{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":{"AWS":"arn:aws:iam::123456789012:%[3]s"},"Action":"secretsmanager:GetSecretValue","Resource":"*"}]}"#
    }
  }
}
`

// TestAliasAndSecretPolicy_AWS points an alias at another key and changes a
// secret's policy in place, and checks changes made outside Picklr are drift
// that apply undoes.
func TestAliasAndSecretPolicy_AWS(t *testing.T) {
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
	kc := kms.NewFromConfig(cfg)
	sm := secretsmanager.NewFromConfig(cfg)
	target := func() string {
		out, err := kc.DescribeKey(ctx, &kms.DescribeKeyInput{KeyId: aws.String("alias/picklr-app")})
		require.NoError(t, err)
		return aws.ToString(out.KeyMetadata.Description)
	}
	policy := func() string {
		out, err := sm.GetResourcePolicy(ctx, &secretsmanager.GetResourcePolicyInput{SecretId: aws.String("picklr-db")})
		require.NoError(t, err)
		return aws.ToString(out.ResourcePolicy)
	}
	keyID := func(desc string) string {
		out, err := kc.ListKeys(ctx, &kms.ListKeysInput{})
		require.NoError(t, err)
		for _, k := range out.Keys {
			d, err := kc.DescribeKey(ctx, &kms.DescribeKeyInput{KeyId: k.KeyId})
			require.NoError(t, err)
			if aws.ToString(d.KeyMetadata.Description) == desc && d.KeyMetadata.KeyState == "Enabled" {
				return aws.ToString(k.KeyId)
			}
		}
		t.Fatalf("no key %s", desc)
		return ""
	}

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(aliasPolicyConfig, endpoint, "blue", "root"))
	mustRun(t, dir, "apply", "--auto-approve")
	t.Cleanup(func() { _, _ = run(t, dir, "destroy", "--auto-approve") })
	assert.Equal(t, "blue", target())
	out := mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	assert.NotContains(t, out, "ERROR")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// Another key and principal change the alias and policy in place.
	writeConfig(t, dir, fmt.Sprintf(aliasPolicyConfig, endpoint, "green", "role/app"))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "aws:KMS.Alias.app will be updated in-place")
	assert.Contains(t, out, "aws:SecretsManager.SecretPolicy.db will be updated in-place")
	assert.NotContains(t, out, "will be replaced")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 2 changed, 0 destroyed")
	assert.Equal(t, "green", target())
	assert.Contains(t, policy(), "role/app")
	out = mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// Changes outside Picklr are drift, and apply restores the configuration.
	_, err = kc.UpdateAlias(ctx, &kms.UpdateAliasInput{AliasName: aws.String("alias/picklr-app"), TargetKeyId: aws.String(keyID("blue"))})
	require.NoError(t, err)
	_, err = sm.PutResourcePolicy(ctx, &secretsmanager.PutResourcePolicyInput{SecretId: aws.String("picklr-db"),
		ResourcePolicy: aws.String(`{"Version":"2012-10-17","Statement":[]}`)})
	require.NoError(t, err)
	out = mustRun(t, dir, "refresh")
	assert.Contains(t, out, "aws:KMS.Alias.app: DRIFTED")
	assert.Contains(t, out, "aws:SecretsManager.SecretPolicy.db: DRIFTED")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 2 changed, 0 destroyed")
	assert.Equal(t, "green", target())
	assert.Contains(t, policy(), "role/app")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")
}
