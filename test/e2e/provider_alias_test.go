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
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const nullAliasConfig = `amends "picklr:/Config.pkl"
import "picklr:/null/Resource.pkl" as Null

providers {
  ["null.second"] { ["label"] = "second" }
}

resources {
  new Null.Resource { name = "main" }
  new Null.Resource {
    name = "other"
    providerAlias = "second"
    triggers { ["main_id"] = "ptr://null_resource/main/id" }
  }
}
`

// TestProviderAlias checks that a resource with providerAlias is managed
// through that provider configuration, recorded in state, and destroyed
// through it.
func TestProviderAlias(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, nullAliasConfig)

	mustRun(t, dir, "validate")
	out := mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "2 added")

	state, err := os.ReadFile(dir + "/.picklr/state.pkl")
	require.NoError(t, err)
	assert.Contains(t, string(state), `provider = "null.second"`)
	assert.Contains(t, string(state), `["null.second"]`)

	out = mustRun(t, dir, "providers")
	assert.Contains(t, out, "null.second (alias of null)")
	assert.Contains(t, out, "settings: label")
	out = mustRun(t, dir, "providers", "--json")
	assert.Contains(t, out, `"alias": "second"`)

	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	out = mustRun(t, dir, "destroy", "--auto-approve")
	assert.Contains(t, out, "2 resources destroyed")
}

// TestProviderAlias_MissingSettings checks that an alias without settings
// is refused before anything is planned.
func TestProviderAlias_MissingSettings(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, `amends "picklr:/Config.pkl"
import "picklr:/null/Resource.pkl" as Null

resources {
  new Null.Resource { name = "other"; providerAlias = "missing" }
}
`)
	for _, cmd := range []string{"validate", "plan"} {
		out, err := run(t, dir, cmd)
		require.Error(t, err, out)
		assert.Contains(t, out, `provider configuration "null.missing" has no settings`)
		assert.Contains(t, out, `providers { ["null.missing"] { ... } }`)
	}
}

const awsAliasConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/SQS.pkl"

aws {
  region = "us-east-1"
  endpoint = "%s"
  accessKey = "test"
  secretKey = "test"
  providerAliases {
    ["west"] { region = "us-west-2" }
  }
  queues {
    new SQS.Queue { name = "east"; queueName = "picklr-alias-east" }
    new SQS.Queue { name = "west"; queueName = "picklr-alias-west"; providerAlias = "west" }
  }
}
`

// TestProviderAlias_AWS checks that an AWS alias creates its resources in
// its own region, inheriting the endpoint and credentials it leaves unset.
func TestProviderAlias_AWS(t *testing.T) {
	endpoint := os.Getenv(awsEndpointEnv)
	if endpoint == "" {
		t.Skipf("set %s to an AWS emulator endpoint to run", awsEndpointEnv)
	}
	t.Setenv("PICKLR_STRICT_DECODE", "1")
	resetEmulator(t, endpoint)

	ctx := context.Background()
	queues := func(region string) []string {
		cfg, err := config.LoadDefaultConfig(ctx,
			config.WithRegion(region),
			config.WithBaseEndpoint(endpoint),
			config.WithCredentialsProvider(credentials.NewStaticCredentialsProvider("test", "test", "")),
		)
		require.NoError(t, err)
		out, err := sqs.NewFromConfig(cfg).ListQueues(ctx, &sqs.ListQueuesInput{QueueNamePrefix: aws.String("picklr-alias-")})
		require.NoError(t, err)
		return out.QueueUrls
	}

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(awsAliasConfig, endpoint))
	mustRun(t, dir, "apply", "--auto-approve")

	east, west := queues("us-east-1"), queues("us-west-2")
	require.Len(t, east, 1)
	assert.Contains(t, east[0], "picklr-alias-east")
	require.Len(t, west, 1)
	assert.Contains(t, west[0], "picklr-alias-west")

	out := mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// Moving the queue to the provider's own configuration replaces it:
	// the old one is deleted in us-west-2, the new one made in us-east-1.
	writeConfig(t, dir, strings.Replace(fmt.Sprintf(awsAliasConfig, endpoint), `; providerAlias = "west"`, "", 1))
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "because its provider configuration changes (aws.west -> aws)")
	assert.Len(t, queues("us-east-1"), 2)
	assert.Empty(t, queues("us-west-2"))

	mustRun(t, dir, "destroy", "--auto-approve")
	assert.Empty(t, queues("us-east-1"))
	assert.Empty(t, queues("us-west-2"))
}

// TestProviderAlias_Move checks that moving a resource to another provider
// configuration replaces it, destroying the old one through the
// configuration state recorded.
func TestProviderAlias_Move(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, nullAliasConfig)
	mustRun(t, dir, "apply", "--auto-approve")

	moved := strings.Replace(nullAliasConfig, `providerAlias = "second"`, `providerAlias = null`, 1)
	writeConfig(t, dir, moved)
	out := mustRun(t, dir, "plan")
	assert.Contains(t, out, "null_resource.other will be replaced, because its provider configuration changes (null.second -> null)")
	assert.Contains(t, out, "Replace: 1")

	out = mustRun(t, dir, "plan", "--markdown")
	assert.Contains(t, out, "because its provider configuration changes (null.second -> null)")

	mustRun(t, dir, "apply", "--auto-approve")
	state, err := os.ReadFile(dir + "/.picklr/state.pkl")
	require.NoError(t, err)
	assert.NotContains(t, string(state), `provider = "null.second"`)

	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")
}
