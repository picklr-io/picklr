package e2e

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/cognitoidentity"
	"github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider"
	"github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// cognitoConfig is a user pool with an app client and an identity pool:
// %[1]s is the emulator endpoint, %[2]d the minimum password length, %[3]t
// whether users can sign up, %[4]s the client's callback URLs and %[5]t
// whether the identity pool allows unauthenticated identities.
const cognitoConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/Cognito.pkl"

aws {
  region = "us-east-1"
  endpoint = "%[1]s"
  accessKey = "test"
  secretKey = "test"

  userPools {
    new Cognito.UserPool {
      name = "users"
      poolName = "users"
      allowUserSelfSignUp = %[3]t
      autoVerifiedAttributes { "email" }
      passwordPolicy { minimumLength = %[2]d }
    }
  }
  userPoolClients {
    new Cognito.UserPoolClient {
      name = "web"
      clientName = "web"
      userPoolId = "ptr://aws:Cognito.UserPool/users/userPoolId"
      allowedOauthFlowsUserPoolClient = true
      allowedOauthFlows { "code" }
      allowedOauthScopes { "openid"; "email" }
      supportedIdentityProviders { "COGNITO" }
      callbackUrls { %[4]s }
    }
  }
  identityPools {
    new Cognito.IdentityPool {
      name = "identities"
      identityPoolName = "identities"
      allowUnauthenticatedIdentities = %[5]t
    }
  }
}
`

// TestCognito_AWS changes a user pool, its app client and an identity pool
// in place and checks changes made outside Picklr are drift that apply
// undoes.
func TestCognito_AWS(t *testing.T) {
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
	idp := cognitoidentityprovider.NewFromConfig(cfg)
	ids := cognitoidentity.NewFromConfig(cfg)
	pool := func() *types.UserPoolType {
		list, err := idp.ListUserPools(ctx, &cognitoidentityprovider.ListUserPoolsInput{MaxResults: aws.Int32(10)})
		require.NoError(t, err)
		require.Len(t, list.UserPools, 1)
		out, err := idp.DescribeUserPool(ctx, &cognitoidentityprovider.DescribeUserPoolInput{UserPoolId: list.UserPools[0].Id})
		require.NoError(t, err)
		return out.UserPool
	}
	client := func(poolID string) *types.UserPoolClientType {
		list, err := idp.ListUserPoolClients(ctx, &cognitoidentityprovider.ListUserPoolClientsInput{UserPoolId: &poolID})
		require.NoError(t, err)
		require.Len(t, list.UserPoolClients, 1)
		out, err := idp.DescribeUserPoolClient(ctx, &cognitoidentityprovider.DescribeUserPoolClientInput{
			UserPoolId: &poolID, ClientId: list.UserPoolClients[0].ClientId})
		require.NoError(t, err)
		return out.UserPoolClient
	}
	identityPool := func() *cognitoidentity.DescribeIdentityPoolOutput {
		list, err := ids.ListIdentityPools(ctx, &cognitoidentity.ListIdentityPoolsInput{MaxResults: aws.Int32(10)})
		require.NoError(t, err)
		require.Len(t, list.IdentityPools, 1)
		out, err := ids.DescribeIdentityPool(ctx, &cognitoidentity.DescribeIdentityPoolInput{IdentityPoolId: list.IdentityPools[0].IdentityPoolId})
		require.NoError(t, err)
		return out
	}

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(cognitoConfig, endpoint, 8, true, `"https://app.example.com/cb"`, false))
	mustRun(t, dir, "apply", "--auto-approve")
	t.Cleanup(func() { _, _ = run(t, dir, "destroy", "--auto-approve") })
	poolID := aws.ToString(pool().Id)
	clientID := aws.ToString(client(poolID).ClientId)
	identityID := aws.ToString(identityPool().IdentityPoolId)
	out := mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	assert.NotContains(t, out, "ERROR")

	// Password policy, sign-up, callbacks and unauthenticated access change in place.
	writeConfig(t, dir, fmt.Sprintf(cognitoConfig, endpoint, 12, false,
		`"https://app.example.com/cb"; "https://admin.example.com/cb"`, true))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "aws:Cognito.UserPool.users will be updated in-place")
	assert.Contains(t, out, "aws:Cognito.UserPoolClient.web will be updated in-place")
	assert.Contains(t, out, "aws:Cognito.IdentityPool.identities will be updated in-place")
	assert.NotContains(t, out, "will be replaced")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 3 changed, 0 destroyed")
	p := pool()
	assert.Equal(t, poolID, aws.ToString(p.Id))
	assert.Equal(t, int32(12), aws.ToInt32(p.Policies.PasswordPolicy.MinimumLength))
	assert.True(t, p.AdminCreateUserConfig.AllowAdminCreateUserOnly)
	c := client(poolID)
	assert.Equal(t, clientID, aws.ToString(c.ClientId))
	assert.ElementsMatch(t, []string{"https://app.example.com/cb", "https://admin.example.com/cb"}, c.CallbackURLs)
	assert.ElementsMatch(t, []string{"openid", "email"}, c.AllowedOAuthScopes)
	ip := identityPool()
	assert.Equal(t, identityID, aws.ToString(ip.IdentityPoolId))
	assert.True(t, ip.AllowUnauthenticatedIdentities)
	out = mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// Changes made outside Picklr are drift, and apply restores them.
	_, err = idp.UpdateUserPool(ctx, &cognitoidentityprovider.UpdateUserPoolInput{UserPoolId: &poolID,
		Policies:              &types.UserPoolPolicyType{PasswordPolicy: &types.PasswordPolicyType{MinimumLength: aws.Int32(6)}},
		AdminCreateUserConfig: &types.AdminCreateUserConfigType{AllowAdminCreateUserOnly: true}})
	require.NoError(t, err)
	_, err = idp.UpdateUserPoolClient(ctx, &cognitoidentityprovider.UpdateUserPoolClientInput{UserPoolId: &poolID, ClientId: &clientID,
		ClientName: aws.String("web"), CallbackURLs: []string{"https://evil.example.com/cb"}})
	require.NoError(t, err)
	out = mustRun(t, dir, "refresh")
	assert.Contains(t, out, "aws:Cognito.UserPool.users: DRIFTED")
	assert.Contains(t, out, "aws:Cognito.UserPoolClient.web: DRIFTED")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 2 changed, 0 destroyed")
	assert.Equal(t, int32(12), aws.ToInt32(pool().Policies.PasswordPolicy.MinimumLength))
	assert.ElementsMatch(t, []string{"https://app.example.com/cb", "https://admin.example.com/cb"}, client(poolID).CallbackURLs)
}
