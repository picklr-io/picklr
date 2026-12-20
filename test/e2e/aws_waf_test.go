package e2e

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/wafv2"
	"github.com/aws/aws-sdk-go-v2/service/wafv2/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// webACLConfig is a web ACL: %[1]s is the emulator endpoint and %[2]s its
// settings.
const webACLConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/WAFv2.pkl"

aws {
  region = "us-east-1"
  endpoint = "%[1]s"
  accessKey = "test"
  secretKey = "test"

  webAcls {
    new WAFv2.WebACL {
      name = "edge"
      webAclName = "picklr-edge"
      %[2]s
    }
  }
}
`

const commonRules = `new WAFv2.WebACLRule {
          name = "common"
          priority = 1
          managedRuleGroupName = "AWSManagedRulesCommonRuleSet"
        }`

// TestWebACL_AWS changes a web ACL's settings in place, checks a change made
// outside Picklr is drift that apply undoes, and destroys it although its
// lock token has changed since it was created.
func TestWebACL_AWS(t *testing.T) {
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
	waf := wafv2.NewFromConfig(cfg)
	get := func() (*types.WebACL, *string) {
		list, err := waf.ListWebACLs(ctx, &wafv2.ListWebACLsInput{Scope: types.ScopeRegional})
		require.NoError(t, err)
		require.Len(t, list.WebACLs, 1)
		s := list.WebACLs[0]
		out, err := waf.GetWebACL(ctx, &wafv2.GetWebACLInput{Id: s.Id, Name: s.Name, Scope: types.ScopeRegional})
		require.NoError(t, err)
		return out.WebACL, out.LockToken
	}

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(webACLConfig, endpoint, "rules { "+commonRules+" }"))
	mustRun(t, dir, "apply", "--auto-approve")
	t.Cleanup(func() { _, _ = run(t, dir, "destroy", "--auto-approve") })
	acl, _ := get()
	id := aws.ToString(acl.Id)
	out := mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	assert.NotContains(t, out, "ERROR")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// A new default action, description, rule and sampling setting change
	// the web ACL in place.
	writeConfig(t, dir, fmt.Sprintf(webACLConfig, endpoint, `description = "edge protection"
      defaultAction = "block"
      sampledRequestsEnabled = false
      rules {
        `+commonRules+`
        new WAFv2.WebACLRule {
          name = "bad-inputs"
          priority = 2
          managedRuleGroupName = "AWSManagedRulesKnownBadInputsRuleSet"
        }
      }`))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "aws:WAFv2.WebACL.edge will be updated in-place")
	assert.NotContains(t, out, "will be replaced")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	acl, token := get()
	assert.Equal(t, id, aws.ToString(acl.Id), "same web ACL")
	assert.NotNil(t, acl.DefaultAction.Block)
	assert.Equal(t, "edge protection", aws.ToString(acl.Description))
	assert.False(t, acl.VisibilityConfig.SampledRequestsEnabled)
	require.Len(t, acl.Rules, 2)
	assert.Equal(t, "bad-inputs", aws.ToString(acl.Rules[1].Name))
	out = mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// A default action changed outside Picklr is drift, and apply restores it.
	_, err = waf.UpdateWebACL(ctx, &wafv2.UpdateWebACLInput{
		Id: acl.Id, Name: acl.Name, Scope: types.ScopeRegional, LockToken: token,
		Description:      acl.Description,
		DefaultAction:    &types.DefaultAction{Allow: &types.AllowAction{}},
		Rules:            acl.Rules,
		VisibilityConfig: acl.VisibilityConfig,
	})
	require.NoError(t, err)
	out = mustRun(t, dir, "refresh")
	assert.Contains(t, out, "aws:WAFv2.WebACL.edge: DRIFTED")
	assert.Contains(t, out, "default_action")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	acl, token = get()
	assert.NotNil(t, acl.DefaultAction.Block)

	// Destroy reads the current lock token rather than the recorded one,
	// which a change outside Picklr has made stale.
	_, err = waf.UpdateWebACL(ctx, &wafv2.UpdateWebACLInput{
		Id: acl.Id, Name: acl.Name, Scope: types.ScopeRegional, LockToken: token,
		Description:      aws.String("changed"),
		DefaultAction:    acl.DefaultAction,
		Rules:            acl.Rules,
		VisibilityConfig: acl.VisibilityConfig,
	})
	require.NoError(t, err)
	out = mustRun(t, dir, "destroy", "--auto-approve")
	assert.NotContains(t, out, "ERROR")
	list, err := waf.ListWebACLs(ctx, &wafv2.ListWebACLsInput{Scope: types.ScopeRegional})
	require.NoError(t, err)
	assert.Empty(t, list.WebACLs)
}
