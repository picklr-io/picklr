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
	"github.com/aws/aws-sdk-go-v2/service/iam"
	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// serviceLinkedRoleConfig is a service-linked role: %[1]s is the emulator
// endpoint and %[2]s its description.
const serviceLinkedRoleConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/IAM.pkl"

aws {
  region = "us-east-1"
  endpoint = "%[1]s"
  accessKey = "test"
  secretKey = "test"

  serviceLinkedRoles {
    new IAM.ServiceLinkedRole { name = "beanstalk"; serviceName = "elasticbeanstalk.amazonaws.com"; description = "%[2]s" }
  }
}
`

// TestServiceLinkedRoleDescription_AWS changes a service-linked role's
// description in place, and checks an edit made outside Picklr is drift
// that apply undoes.
func TestServiceLinkedRoleDescription_AWS(t *testing.T) {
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
	role := func() iamtypes.Role {
		out, err := client.ListRoles(ctx, &iam.ListRolesInput{PathPrefix: aws.String("/aws-service-role/")})
		require.NoError(t, err)
		var roles []iamtypes.Role
		for _, r := range out.Roles {
			if strings.Contains(aws.ToString(r.Path), "elasticbeanstalk") {
				roles = append(roles, r)
			}
		}
		require.Len(t, roles, 1)
		got, err := client.GetRole(ctx, &iam.GetRoleInput{RoleName: roles[0].RoleName})
		require.NoError(t, err)
		return *got.Role
	}

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(serviceLinkedRoleConfig, endpoint, "Beanstalk environments"))
	mustRun(t, dir, "apply", "--auto-approve")
	t.Cleanup(func() { _, _ = run(t, dir, "destroy", "--auto-approve") })
	id := aws.ToString(role().RoleId)
	out := mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	assert.NotContains(t, out, "ERROR")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// A new description updates the role in place.
	writeConfig(t, dir, fmt.Sprintf(serviceLinkedRoleConfig, endpoint, "Beanstalk apps"))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "aws:IAM.ServiceLinkedRole.beanstalk will be updated in-place")
	assert.NotContains(t, out, "will be replaced")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	r := role()
	assert.Equal(t, id, aws.ToString(r.RoleId), "same role")
	assert.Equal(t, "Beanstalk apps", aws.ToString(r.Description))
	out = mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// An edit made outside Picklr is drift, and apply restores it.
	_, err = client.UpdateRoleDescription(ctx, &iam.UpdateRoleDescriptionInput{RoleName: r.RoleName, Description: aws.String("edited")})
	require.NoError(t, err)
	out = mustRun(t, dir, "refresh")
	assert.Contains(t, out, "aws:IAM.ServiceLinkedRole.beanstalk: DRIFTED")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	assert.Equal(t, "Beanstalk apps", aws.ToString(role().Description))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")
}
