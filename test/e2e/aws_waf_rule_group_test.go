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

// wafRuleGroupConfig is a regional WAF rule group: %[1]s is the emulator
// endpoint and %[2]s its settings.
const wafRuleGroupConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/WAFv2.pkl"

aws {
  region = "us-east-1"
  endpoint = "%[1]s"
  accessKey = "test"
  secretKey = "test"

  wafRuleGroups {
    new WAFv2.RuleGroup {
      name = "blocklist"
      ruleGroupName = "blocklist"
      capacity = 100
      %[2]s
    }
  }
}
`

// TestWAFRuleGroup_AWS changes a rule group's description and visibility
// settings in place, and checks a change made outside Picklr is drift that
// apply undoes.
func TestWAFRuleGroup_AWS(t *testing.T) {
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
	client := wafv2.NewFromConfig(cfg)
	group := func() (*wafv2.GetRuleGroupOutput, string) {
		list, err := client.ListRuleGroups(ctx, &wafv2.ListRuleGroupsInput{Scope: types.ScopeRegional})
		require.NoError(t, err)
		require.Len(t, list.RuleGroups, 1)
		s := list.RuleGroups[0]
		out, err := client.GetRuleGroup(ctx, &wafv2.GetRuleGroupInput{Id: s.Id, Name: s.Name, Scope: types.ScopeRegional})
		require.NoError(t, err)
		return out, aws.ToString(s.Id)
	}

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(wafRuleGroupConfig, endpoint, `description = "Blocked clients"`))
	mustRun(t, dir, "apply", "--auto-approve")
	t.Cleanup(func() { _, _ = run(t, dir, "destroy", "--auto-approve") })
	_, id := group()
	out := mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	assert.NotContains(t, out, "ERROR")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// A new description, metric name and sampling setting change the rule
	// group in place.
	settings := `description = "Known bad clients"
      metricName = "badclients"
      sampledRequestsEnabled = false`
	writeConfig(t, dir, fmt.Sprintf(wafRuleGroupConfig, endpoint, settings))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "aws:WAFv2.RuleGroup.blocklist will be updated in-place")
	assert.NotContains(t, out, "will be replaced")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	g, gid := group()
	assert.Equal(t, id, gid, "same rule group")
	assert.Equal(t, "Known bad clients", aws.ToString(g.RuleGroup.Description))
	assert.Equal(t, "badclients", aws.ToString(g.RuleGroup.VisibilityConfig.MetricName))
	assert.False(t, g.RuleGroup.VisibilityConfig.SampledRequestsEnabled)
	out = mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// A change made outside Picklr is drift, and apply restores it.
	_, err = client.UpdateRuleGroup(ctx, &wafv2.UpdateRuleGroupInput{
		Id: g.RuleGroup.Id, Name: g.RuleGroup.Name, Scope: types.ScopeRegional, LockToken: g.LockToken,
		Description: aws.String("changed"), VisibilityConfig: g.RuleGroup.VisibilityConfig,
	})
	require.NoError(t, err)
	out = mustRun(t, dir, "refresh")
	assert.Contains(t, out, "aws:WAFv2.RuleGroup.blocklist: DRIFTED")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	g, _ = group()
	assert.Equal(t, "Known bad clients", aws.ToString(g.RuleGroup.Description))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")
}
