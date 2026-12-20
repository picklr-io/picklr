package e2e

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/efs"
	"github.com/aws/aws-sdk-go-v2/service/efs/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// efsConfig is an EFS file system: %[1]s is the emulator endpoint and %[2]s
// its lifecycle settings.
const efsConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/EFS.pkl"

aws {
  region = "us-east-1"
  endpoint = "%[1]s"
  accessKey = "test"
  secretKey = "test"

  fileSystems {
    new EFS.FileSystem {
      name = "shared"
      creationToken = "shared"
      %[2]s
    }
  }
}
`

// TestEFSLifecycle_AWS sets a file system's lifecycle policies, changes and
// removes them in place, and checks policies changed outside Picklr are
// drift that apply undoes.
func TestEFSLifecycle_AWS(t *testing.T) {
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
	fs := efs.NewFromConfig(cfg)
	fileSystem := func() string {
		out, err := fs.DescribeFileSystems(ctx, &efs.DescribeFileSystemsInput{})
		require.NoError(t, err)
		require.Len(t, out.FileSystems, 1)
		return *out.FileSystems[0].FileSystemId
	}
	policies := func(id string) []types.LifecyclePolicy {
		out, err := fs.DescribeLifecycleConfiguration(ctx, &efs.DescribeLifecycleConfigurationInput{FileSystemId: &id})
		require.NoError(t, err)
		return out.LifecyclePolicies
	}

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(efsConfig, endpoint, `transitionToIa = "AFTER_30_DAYS"`))
	mustRun(t, dir, "apply", "--auto-approve")
	t.Cleanup(func() { _, _ = run(t, dir, "destroy", "--auto-approve") })
	id := fileSystem()
	assert.Equal(t, []types.LifecyclePolicy{{TransitionToIA: types.TransitionToIARulesAfter30Days}}, policies(id))
	out := mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	assert.NotContains(t, out, "ERROR")

	// New transitions change in place.
	writeConfig(t, dir, fmt.Sprintf(efsConfig, endpoint, `transitionToIa = "AFTER_7_DAYS"
      transitionToPrimaryStorageClass = "AFTER_1_ACCESS"`))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "aws:EFS.FileSystem.shared will be updated in-place")
	assert.NotContains(t, out, "will be replaced")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	assert.Equal(t, id, fileSystem())
	assert.ElementsMatch(t, []types.LifecyclePolicy{
		{TransitionToIA: types.TransitionToIARulesAfter7Days},
		{TransitionToPrimaryStorageClass: types.TransitionToPrimaryStorageClassRulesAfter1Access},
	}, policies(id))
	out = mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// Policies removed outside Picklr are drift, and apply restores them.
	_, err = fs.PutLifecycleConfiguration(ctx, &efs.PutLifecycleConfigurationInput{FileSystemId: &id, LifecyclePolicies: []types.LifecyclePolicy{}})
	require.NoError(t, err)
	out = mustRun(t, dir, "refresh")
	assert.Contains(t, out, "aws:EFS.FileSystem.shared: DRIFTED")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	assert.Len(t, policies(id), 2)

	// Removing the settings removes the policies.
	writeConfig(t, dir, fmt.Sprintf(efsConfig, endpoint, ""))
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	assert.Empty(t, policies(id))
}
