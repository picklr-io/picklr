package e2e

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/wafv2"
	"github.com/aws/aws-sdk-go-v2/service/wafv2/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ipSetConfig is an IP set: %[1]s is the emulator endpoint and %[2]s its
// addresses.
const ipSetConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/WAFv2.pkl"

aws {
  region = "us-east-1"
  endpoint = "%[1]s"
  accessKey = "test"
  secretKey = "test"

  ipSets {
    new WAFv2.IPSet {
      name = "office"
      ipSetName = "picklr-office"
      addresses { %[2]s }
    }
  }
}
`

// TestIPSet_AWS changes an IP set's addresses in place, checks an address
// added outside Picklr is drift that apply undoes, and destroys the set
// although its lock token has changed since it was created.
func TestIPSet_AWS(t *testing.T) {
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
	get := func() (*types.IPSet, *string) {
		list, err := waf.ListIPSets(ctx, &wafv2.ListIPSetsInput{Scope: types.ScopeRegional})
		require.NoError(t, err)
		require.Len(t, list.IPSets, 1)
		s := list.IPSets[0]
		out, err := waf.GetIPSet(ctx, &wafv2.GetIPSetInput{Id: s.Id, Name: s.Name, Scope: types.ScopeRegional})
		require.NoError(t, err)
		return out.IPSet, out.LockToken
	}

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(ipSetConfig, endpoint, `"10.0.0.0/24"`))
	mustRun(t, dir, "apply", "--auto-approve")
	t.Cleanup(func() { _, _ = run(t, dir, "destroy", "--auto-approve") })
	set, _ := get()
	id := *set.Id
	out := mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	assert.NotContains(t, out, "ERROR")

	// New addresses change the set in place.
	writeConfig(t, dir, fmt.Sprintf(ipSetConfig, endpoint, `"10.0.0.0/24" "192.168.1.0/24"`))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "aws:WAFv2.IPSet.office will be updated in-place")
	assert.NotContains(t, out, "will be replaced")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	set, token := get()
	assert.Equal(t, id, *set.Id, "same IP set")
	assert.ElementsMatch(t, []string{"10.0.0.0/24", "192.168.1.0/24"}, set.Addresses)
	out = mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// An address added outside Picklr is drift, and apply removes it.
	_, err = waf.UpdateIPSet(ctx, &wafv2.UpdateIPSetInput{Id: set.Id, Name: set.Name, Scope: types.ScopeRegional,
		LockToken: token, Addresses: append(set.Addresses, "203.0.113.0/24")})
	require.NoError(t, err)
	out = mustRun(t, dir, "refresh")
	assert.Contains(t, out, "aws:WAFv2.IPSet.office: DRIFTED")
	assert.Contains(t, out, "addresses")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	set, token = get()
	assert.ElementsMatch(t, []string{"10.0.0.0/24", "192.168.1.0/24"}, set.Addresses)

	// Destroy reads the current lock token, which this change makes stale.
	_, err = waf.UpdateIPSet(ctx, &wafv2.UpdateIPSetInput{Id: set.Id, Name: set.Name, Scope: types.ScopeRegional,
		LockToken: token, Addresses: set.Addresses})
	require.NoError(t, err)
	out = mustRun(t, dir, "destroy", "--auto-approve")
	assert.NotContains(t, out, "ERROR")
	list, err := waf.ListIPSets(ctx, &wafv2.ListIPSetsInput{Scope: types.ScopeRegional})
	require.NoError(t, err)
	assert.Empty(t, list.IPSets)
}
