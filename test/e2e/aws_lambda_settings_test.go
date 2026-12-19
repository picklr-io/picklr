package e2e

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	lambdatypes "github.com/aws/aws-sdk-go-v2/service/lambda/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// lambdaSettingsConfig is a function with settings: %[1]s is the emulator
// endpoint, %[2]s the function's settings.
const lambdaSettingsConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/IAM.pkl"
import "picklr:/aws/Lambda.pkl"

aws {
  region = "us-east-1"
  endpoint = "%[1]s"
  accessKey = "test"
  secretKey = "test"

  roles {
    new IAM.Role {
      name = "picklr-settings-role"
      assumeRolePolicy = #"{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":{"Service":"lambda.amazonaws.com"},"Action":"sts:AssumeRole"}]}"#
    }
  }
  functions {
    new Lambda.Function {
      name = "fn"
      functionName = "picklr-settings-fn"
      runtime = "nodejs20.x"
      handler = "index.handler"
      role = "ptr://aws:IAM.Role/picklr-settings-role/arn"
      code = read("fn.zip")
      %[2]s
    }
  }
}
`

// TestLambdaSettings_AWS changes a function's memory, timeout, environment,
// description and tags, checks each change is an in-place update, and that a
// setting changed outside Picklr is drift that apply undoes.
func TestLambdaSettings_AWS(t *testing.T) {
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
	lambdac := lambda.NewFromConfig(cfg)
	live := func() *lambda.GetFunctionConfigurationOutput {
		out, err := lambdac.GetFunctionConfiguration(ctx, &lambda.GetFunctionConfigurationInput{FunctionName: aws.String("picklr-settings-fn")})
		require.NoError(t, err)
		return out
	}

	dir := t.TempDir()
	writeZip(t, filepath.Join(dir, "fn.zip"), "exports.handler = async () => 1;\n")
	writeConfig(t, dir, fmt.Sprintf(lambdaSettingsConfig, endpoint, `description = "first"
      memorySize = 256
      timeoutSeconds = 10
      environment { ["MODE"] = "one" }`))
	mustRun(t, dir, "apply", "--auto-approve")
	t.Cleanup(func() { _, _ = run(t, dir, "destroy", "--auto-approve") })

	fn := live()
	assert.Equal(t, "first", aws.ToString(fn.Description))
	assert.EqualValues(t, 256, aws.ToInt32(fn.MemorySize))
	assert.EqualValues(t, 10, aws.ToInt32(fn.Timeout))
	require.NotNil(t, fn.Environment)
	assert.Equal(t, map[string]string{"MODE": "one"}, fn.Environment.Variables)
	out := mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	assert.NotContains(t, out, "ERROR")

	// Every setting changes in place.
	writeConfig(t, dir, fmt.Sprintf(lambdaSettingsConfig, endpoint, `description = "second"
      memorySize = 512
      timeoutSeconds = 20
      environment { ["MODE"] = "two"; ["LEVEL"] = "debug" }
      tags { ["team"] = "data" }`))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "aws:Lambda.Function.fn will be updated in-place")
	assert.NotContains(t, out, "will be replaced")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	fn = live()
	assert.Equal(t, "second", aws.ToString(fn.Description))
	assert.EqualValues(t, 512, aws.ToInt32(fn.MemorySize))
	assert.EqualValues(t, 20, aws.ToInt32(fn.Timeout))
	assert.Equal(t, map[string]string{"MODE": "two", "LEVEL": "debug"}, fn.Environment.Variables)
	tags, err := lambdac.ListTags(ctx, &lambda.ListTagsInput{Resource: fn.FunctionArn})
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"team": "data"}, tags.Tags)
	out = mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// Settings changed outside Picklr are drift, and apply restores them.
	_, err = lambdac.UpdateFunctionConfiguration(ctx, &lambda.UpdateFunctionConfigurationInput{
		FunctionName: aws.String("picklr-settings-fn"),
		MemorySize:   aws.Int32(1024),
		Environment:  &lambdatypes.Environment{Variables: map[string]string{"MODE": "hacked"}},
	})
	require.NoError(t, err)
	out = mustRun(t, dir, "refresh")
	assert.Contains(t, out, "aws:Lambda.Function.fn: DRIFTED")
	assert.Contains(t, out, "memory_size")
	assert.Contains(t, out, "environment")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "1 changed, 0 destroyed")
	fn = live()
	assert.EqualValues(t, 512, aws.ToInt32(fn.MemorySize))
	assert.Equal(t, map[string]string{"MODE": "two", "LEVEL": "debug"}, fn.Environment.Variables)

	// Removing settings restores AWS's defaults.
	writeConfig(t, dir, fmt.Sprintf(lambdaSettingsConfig, endpoint, ""))
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	fn = live()
	assert.EqualValues(t, 128, aws.ToInt32(fn.MemorySize))
	assert.EqualValues(t, 3, aws.ToInt32(fn.Timeout))
	assert.Empty(t, aws.ToString(fn.Description))
	if fn.Environment != nil {
		assert.Empty(t, fn.Environment.Variables)
	}
	tags, err = lambdac.ListTags(ctx, &lambda.ListTagsInput{Resource: fn.FunctionArn})
	require.NoError(t, err)
	assert.Empty(t, tags.Tags)
}
