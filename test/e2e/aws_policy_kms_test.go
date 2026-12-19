package e2e

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	"github.com/aws/aws-sdk-go-v2/service/kms"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// policyKMSConfig is a role with an attached managed policy, and a KMS key:
// %[1]s is the emulator endpoint, %[2]s the action the policy allows and
// %[3]s the key's settings.
const policyKMSConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/IAM.pkl"
import "picklr:/aws/KMS.pkl"

aws {
  region = "us-east-1"
  endpoint = "%[1]s"
  accessKey = "test"
  secretKey = "test"

  roles {
    new IAM.Role {
      name = "app"
      assumeRolePolicy = #"{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":{"Service":"ec2.amazonaws.com"},"Action":"sts:AssumeRole"}]}"#
    }
  }
  policies {
    new IAM.Policy {
      name = "app-access"
      policy = #"{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Action":"%[2]s","Resource":"*"}]}"#
    }
  }
  policyAttachments {
    new IAM.PolicyAttachment {
      name = "app-access"
      policyArn = "ptr://aws:IAM.Policy/app-access/arn"
      roles { "ptr://aws:IAM.Role/app/name" }
    }
  }
  keys {
    new KMS.Key {
      name = "data"
      %[3]s
    }
  }
}
`

// TestPolicyAndKey_AWS edits a managed policy (more often than IAM keeps
// versions) and a KMS key in place, checks the policy stays attached, and
// that changes made outside Picklr are drift that apply undoes.
func TestPolicyAndKey_AWS(t *testing.T) {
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
	iamc, kmsc := iam.NewFromConfig(cfg), kms.NewFromConfig(cfg)
	policyARN := func() string {
		out, err := iamc.ListAttachedRolePolicies(ctx, &iam.ListAttachedRolePoliciesInput{RoleName: aws.String("app")})
		require.NoError(t, err)
		require.Len(t, out.AttachedPolicies, 1, "the policy stays attached")
		return aws.ToString(out.AttachedPolicies[0].PolicyArn)
	}
	document := func(arn string) string {
		pol, err := iamc.GetPolicy(ctx, &iam.GetPolicyInput{PolicyArn: &arn})
		require.NoError(t, err)
		v, err := iamc.GetPolicyVersion(ctx, &iam.GetPolicyVersionInput{PolicyArn: &arn, VersionId: pol.Policy.DefaultVersionId})
		require.NoError(t, err)
		doc, err := url.QueryUnescape(aws.ToString(v.PolicyVersion.Document))
		require.NoError(t, err)
		return doc
	}
	key := func() (string, string, bool, bool) {
		keys, err := kmsc.ListKeys(ctx, &kms.ListKeysInput{})
		require.NoError(t, err)
		require.Len(t, keys.Keys, 1)
		id := aws.ToString(keys.Keys[0].KeyId)
		d, err := kmsc.DescribeKey(ctx, &kms.DescribeKeyInput{KeyId: &id})
		require.NoError(t, err)
		rot, err := kmsc.GetKeyRotationStatus(ctx, &kms.GetKeyRotationStatusInput{KeyId: &id})
		require.NoError(t, err)
		return id, aws.ToString(d.KeyMetadata.Description), d.KeyMetadata.Enabled, rot.KeyRotationEnabled
	}

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(policyKMSConfig, endpoint, "s3:GetObject", `description = "app data"`))
	mustRun(t, dir, "apply", "--auto-approve")
	t.Cleanup(func() { _, _ = run(t, dir, "destroy", "--auto-approve") })
	arn := policyARN()
	keyID, _, _, _ := key()
	out := mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	assert.NotContains(t, out, "ERROR")

	// Six edits: more than the five versions IAM keeps.
	for i, action := range []string{"s3:PutObject", "s3:ListBucket", "s3:DeleteObject", "sqs:SendMessage", "sns:Publish", "dynamodb:GetItem"} {
		writeConfig(t, dir, fmt.Sprintf(policyKMSConfig, endpoint, action, `description = "app data"`))
		out = mustRun(t, dir, "apply", "--auto-approve")
		assert.Contains(t, out, "0 added, 1 changed, 0 destroyed", "edit %d", i)
		assert.Equal(t, arn, policyARN())
		assert.Contains(t, document(arn), action)
	}
	versions, err := iamc.ListPolicyVersions(ctx, &iam.ListPolicyVersionsInput{PolicyArn: &arn})
	require.NoError(t, err)
	assert.LessOrEqual(t, len(versions.Versions), 5)

	// The key's description, state and rotation change in place.
	writeConfig(t, dir, fmt.Sprintf(policyKMSConfig, endpoint, "dynamodb:GetItem", `description = "customer data"
      enabled = false
      enableKeyRotation = true`))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "aws:KMS.Key.data will be updated in-place")
	assert.NotContains(t, out, "will be replaced")
	mustRun(t, dir, "apply", "--auto-approve")
	id, desc, enabled, rotation := key()
	assert.Equal(t, keyID, id)
	assert.Equal(t, "customer data", desc)
	assert.False(t, enabled)
	assert.True(t, rotation)
	out = mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// Changes made outside Picklr are drift, and apply undoes them. (Make
	// room for the out-of-band version first: Picklr keeps the policy at
	// IAM's five-version limit.)
	for _, v := range versions.Versions {
		if !v.IsDefaultVersion {
			_, err = iamc.DeletePolicyVersion(ctx, &iam.DeletePolicyVersionInput{PolicyArn: &arn, VersionId: v.VersionId})
			require.NoError(t, err)
			break
		}
	}
	_, err = iamc.CreatePolicyVersion(ctx, &iam.CreatePolicyVersionInput{PolicyArn: &arn, SetAsDefault: true,
		PolicyDocument: aws.String(`{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Action":"*","Resource":"*"}]}`)})
	require.NoError(t, err)
	_, err = kmsc.EnableKey(ctx, &kms.EnableKeyInput{KeyId: &keyID})
	require.NoError(t, err)
	out = mustRun(t, dir, "refresh")
	assert.Contains(t, out, "aws:IAM.Policy.app-access: DRIFTED")
	assert.Contains(t, out, "aws:KMS.Key.data: DRIFTED")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 2 changed, 0 destroyed")
	assert.True(t, strings.Contains(document(arn), "dynamodb:GetItem"))
	_, _, enabled, _ = key()
	assert.False(t, enabled)

	// Destroy removes the policy's old versions first, as IAM requires.
	writeConfig(t, dir, fmt.Sprintf(policyKMSConfig, endpoint, "dynamodb:GetItem", `description = "customer data"
      enableKeyRotation = true`))
	mustRun(t, dir, "apply", "--auto-approve")
	out = mustRun(t, dir, "destroy", "--auto-approve")
	assert.NotContains(t, out, "ERROR")
	_, err = iamc.GetPolicy(ctx, &iam.GetPolicyInput{PolicyArn: &arn})
	assert.Error(t, err)
}
