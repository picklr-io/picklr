package e2e

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// archiveLambdaConfig zips src/ into a Lambda function's code: %s is the
// emulator endpoint.
const archiveLambdaConfig = `amends "picklr:/Config.pkl"
import "picklr:/archive/Archive.pkl"
import "picklr:/aws/IAM.pkl"
import "picklr:/aws/Lambda.pkl"

resources {
  new Archive.File {
    name = "code"
    outputPath = "build/code.zip"
    sourceDir = "src"
    excludes { "*.md" }
  }
}

aws {
  region = "us-east-1"
  endpoint = "%s"
  accessKey = "test"
  secretKey = "test"

  roles {
    new IAM.Role {
      name = "picklr-archive-role"
      assumeRolePolicy = #"{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":{"Service":"lambda.amazonaws.com"},"Action":"sts:AssumeRole"}]}"#
    }
  }
  functions {
    new Lambda.Function {
      name = "fn"
      functionName = "picklr-archive-fn"
      runtime = "nodejs20.x"
      handler = "index.handler"
      role = "ptr://aws:IAM.Role/picklr-archive-role/arn"
      code = "ptr://archive_file/code/output_path"
      codeSha256 = "ptr://archive_file/code/output_base64sha256"
    }
  }
}
`

// TestArchiveLambda_AWS deploys a function from an archive_file, then edits
// a source file: the archive is rebuilt and the function's code updated in
// place.
func TestArchiveLambda_AWS(t *testing.T) {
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
	liveHash := func() string {
		out, err := lambdac.GetFunctionConfiguration(ctx, &lambda.GetFunctionConfigurationInput{FunctionName: aws.String("picklr-archive-fn")})
		require.NoError(t, err)
		return aws.ToString(out.CodeSha256)
	}
	zipHash := func(dir string) string {
		b, err := os.ReadFile(filepath.Join(dir, "build", "code.zip"))
		require.NoError(t, err)
		sum := sha256.Sum256(b)
		return base64.StdEncoding.EncodeToString(sum[:])
	}

	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "src"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "src", "index.js"), []byte("exports.handler = async () => 1;\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "src", "README.md"), []byte("notes\n"), 0o644))
	writeConfig(t, dir, fmt.Sprintf(archiveLambdaConfig, endpoint))
	mustRun(t, dir, "apply", "--auto-approve")
	t.Cleanup(func() { _, _ = run(t, dir, "destroy", "--auto-approve") })
	first := zipHash(dir)
	assert.Equal(t, first, liveHash())
	out := mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes", out)

	// An excluded file doesn't change the archive.
	require.NoError(t, os.WriteFile(filepath.Join(dir, "src", "README.md"), []byte("more notes\n"), 0o644))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes", out)

	require.NoError(t, os.WriteFile(filepath.Join(dir, "src", "index.js"), []byte("exports.handler = async () => 2;\n"), 0o644))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "archive_file.code will be replaced", out)
	assert.Contains(t, out, "forces replacement", out)
	assert.Contains(t, out, "aws:Lambda.Function.fn will be updated in-place", out)
	mustRun(t, dir, "apply", "--auto-approve")
	second := zipHash(dir)
	assert.NotEqual(t, first, second)
	assert.Equal(t, second, liveHash())
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes", out)

	mustRun(t, dir, "destroy", "--auto-approve")
	_, err = os.Stat(filepath.Join(dir, "build", "code.zip"))
	assert.True(t, os.IsNotExist(err), "archive removed")
}
