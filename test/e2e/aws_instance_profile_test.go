package e2e

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// instanceProfileConfig is an instance profile holding one of two roles:
// %[1]s is the emulator endpoint and %[2]s the profile's role.
const instanceProfileConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/IAM.pkl"

aws {
  region = "us-east-1"
  endpoint = "%[1]s"
  accessKey = "test"
  secretKey = "test"

  roles {
    for (r in List("web", "batch")) {
      new IAM.Role {
        name = r
        assumeRolePolicy = #"{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":{"Service":"ec2.amazonaws.com"},"Action":"sts:AssumeRole"}]}"#
      }
    }
  }
  instanceProfiles {
    new IAM.InstanceProfile { name = "app"; role = "ptr://aws:IAM.Role/%[2]s/name" }
  }
}
`

// TestInstanceProfileRole_AWS swaps an instance profile's role in place, and
// checks a role swapped outside Picklr is drift that apply undoes, though
// the role is a reference.
func TestInstanceProfileRole_AWS(t *testing.T) {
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
	client := iam.NewFromConfig(cfg)
	profile := func() (string, []string) {
		out, err := client.GetInstanceProfile(ctx, &iam.GetInstanceProfileInput{InstanceProfileName: aws.String("app")})
		require.NoError(t, err)
		var roles []string
		for _, r := range out.InstanceProfile.Roles {
			roles = append(roles, aws.ToString(r.RoleName))
		}
		return aws.ToString(out.InstanceProfile.InstanceProfileId), roles
	}

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(instanceProfileConfig, endpoint, "web"))
	mustRun(t, dir, "apply", "--auto-approve")
	t.Cleanup(func() { _, _ = run(t, dir, "destroy", "--auto-approve") })
	id, roles := profile()
	assert.Equal(t, []string{"web"}, roles)
	out := mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	assert.NotContains(t, out, "ERROR")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// A new role is swapped in place.
	writeConfig(t, dir, fmt.Sprintf(instanceProfileConfig, endpoint, "batch"))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "aws:IAM.InstanceProfile.app will be updated in-place")
	assert.NotContains(t, out, "will be replaced")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	gotID, roles := profile()
	assert.Equal(t, id, gotID, "same instance profile")
	assert.Equal(t, []string{"batch"}, roles)
	out = mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// A role swapped outside Picklr is drift, and apply restores it.
	_, err = client.RemoveRoleFromInstanceProfile(ctx, &iam.RemoveRoleFromInstanceProfileInput{InstanceProfileName: aws.String("app"), RoleName: aws.String("batch")})
	require.NoError(t, err)
	_, err = client.AddRoleToInstanceProfile(ctx, &iam.AddRoleToInstanceProfileInput{InstanceProfileName: aws.String("app"), RoleName: aws.String("web")})
	require.NoError(t, err)
	out = mustRun(t, dir, "refresh")
	assert.Contains(t, out, "aws:IAM.InstanceProfile.app: DRIFTED")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	_, roles = profile()
	assert.Equal(t, []string{"batch"}, roles)
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")
}
