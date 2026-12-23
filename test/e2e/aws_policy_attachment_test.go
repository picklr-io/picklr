package e2e

import (
	"context"
	"fmt"
	"os"
	"sort"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// policyAttachmentConfig attaches a policy to some of two users and a
// role: %[1]s is the emulator endpoint and %[2]s the attachment's members.
const policyAttachmentConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/IAM.pkl"

aws {
  region = "us-east-1"
  endpoint = "%[1]s"
  accessKey = "test"
  secretKey = "test"

  policies {
    new IAM.Policy {
      name = "read-logs"
      policy = #"{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Action":"logs:Get*","Resource":"*"}]}"#
    }
  }
  users {
    new IAM.User { name = "alice" }
    new IAM.User { name = "bob" }
  }
  roles {
    new IAM.Role {
      name = "ci"
      assumeRolePolicy = #"{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":{"Service":"ec2.amazonaws.com"},"Action":"sts:AssumeRole"}]}"#
    }
  }
  policyAttachments {
    new IAM.PolicyAttachment {
      name = "read-logs"
      policyArn = "ptr://aws:IAM.Policy/read-logs/arn"
      %[2]s
    }
  }
}
`

// TestPolicyAttachmentMembers_AWS changes a policy attachment's members in
// place, and checks members changed outside Picklr are drift that apply
// undoes, though the members are references.
func TestPolicyAttachmentMembers_AWS(t *testing.T) {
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
	policyArn := func() string {
		out, err := client.ListPolicies(ctx, &iam.ListPoliciesInput{Scope: "Local"})
		require.NoError(t, err)
		for _, p := range out.Policies {
			if aws.ToString(p.PolicyName) == "read-logs" {
				return aws.ToString(p.Arn)
			}
		}
		t.Fatal("policy not found")
		return ""
	}
	members := func() (users, roles []string) {
		out, err := client.ListEntitiesForPolicy(ctx, &iam.ListEntitiesForPolicyInput{PolicyArn: aws.String(policyArn())})
		require.NoError(t, err)
		for _, u := range out.PolicyUsers {
			users = append(users, aws.ToString(u.UserName))
		}
		for _, r := range out.PolicyRoles {
			roles = append(roles, aws.ToString(r.RoleName))
		}
		sort.Strings(users)
		return users, roles
	}

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(policyAttachmentConfig, endpoint, `users { "ptr://aws:IAM.User/alice/name" }`))
	mustRun(t, dir, "apply", "--auto-approve")
	t.Cleanup(func() { _, _ = run(t, dir, "destroy", "--auto-approve") })
	users, roles := members()
	assert.Equal(t, []string{"alice"}, users)
	assert.Empty(t, roles)
	out := mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	assert.NotContains(t, out, "ERROR")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// Another user and a role update the attachment in place.
	writeConfig(t, dir, fmt.Sprintf(policyAttachmentConfig, endpoint, `users { "ptr://aws:IAM.User/alice/name"; "ptr://aws:IAM.User/bob/name" }
      roles { "ptr://aws:IAM.Role/ci/name" }`))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "aws:IAM.PolicyAttachment.read-logs will be updated in-place")
	assert.NotContains(t, out, "will be replaced")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	users, roles = members()
	assert.Equal(t, []string{"alice", "bob"}, users)
	assert.Equal(t, []string{"ci"}, roles)
	out = mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// A member detached outside Picklr is drift, and apply re-attaches it.
	_, err = client.DetachUserPolicy(ctx, &iam.DetachUserPolicyInput{UserName: aws.String("bob"), PolicyArn: aws.String(policyArn())})
	require.NoError(t, err)
	out = mustRun(t, dir, "refresh")
	assert.Contains(t, out, "aws:IAM.PolicyAttachment.read-logs: DRIFTED")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	users, _ = members()
	assert.Equal(t, []string{"alice", "bob"}, users)
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// Removing members detaches only them.
	writeConfig(t, dir, fmt.Sprintf(policyAttachmentConfig, endpoint, `users { "ptr://aws:IAM.User/bob/name" }`))
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	users, roles = members()
	assert.Equal(t, []string{"bob"}, users)
	assert.Empty(t, roles)
}
