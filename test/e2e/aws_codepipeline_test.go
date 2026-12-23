package e2e

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/codepipeline"
	cptypes "github.com/aws/aws-sdk-go-v2/service/codepipeline/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// codePipelineConfig is a two-stage pipeline: %[1]s is the emulator
// endpoint, %[2]s the source object key and %[3]s the build stage's name.
const codePipelineConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/CodePipeline.pkl"
import "picklr:/aws/IAM.pkl"
import "picklr:/aws/S3.pkl"

aws {
  region = "us-east-1"
  endpoint = "%[1]s"
  accessKey = "test"
  secretKey = "test"

  buckets {
    new S3.Bucket { name = "artifacts"; bucket = "picklr-pipeline-artifacts" }
  }
  roles {
    new IAM.Role {
      name = "pipeline"
      assumeRolePolicy = #"{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":{"Service":"codepipeline.amazonaws.com"},"Action":"sts:AssumeRole"}]}"#
    }
  }
  codePipelines {
    new CodePipeline.Pipeline {
      name = "release"
      roleArn = "ptr://aws:IAM.Role/pipeline/arn"
      artifactStore { location = "ptr://aws:S3.Bucket/artifacts/name" }
      stages {
        new {
          name = "Source"
          actions {
            new {
              name = "Fetch"
              actionTypeId { category = "Source"; owner = "AWS"; provider = "S3" }
              configuration { ["S3Bucket"] = "picklr-pipeline-source"; ["S3ObjectKey"] = "%[2]s" }
              outputArtifacts { new { name = "src" } }
            }
          }
        }
        new {
          name = "%[3]s"
          actions {
            new {
              name = "Compile"
              actionTypeId { category = "Build"; owner = "AWS"; provider = "CodeBuild" }
              configuration { ["ProjectName"] = "app" }
              inputArtifacts { new { name = "src" } }
            }
          }
        }
      }
    }
  }
}
`

// TestCodePipeline_AWS changes a pipeline's stages in place, and checks
// changes made outside Picklr are drift that apply undoes.
func TestCodePipeline_AWS(t *testing.T) {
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
	client := codepipeline.NewFromConfig(cfg)
	pipeline := func() *cptypes.PipelineDeclaration {
		out, err := client.GetPipeline(ctx, &codepipeline.GetPipelineInput{Name: aws.String("release")})
		require.NoError(t, err)
		return out.Pipeline
	}

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(codePipelineConfig, endpoint, "app.zip", "Build"))
	mustRun(t, dir, "apply", "--auto-approve")
	t.Cleanup(func() { _, _ = run(t, dir, "destroy", "--auto-approve") })
	out := mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	assert.NotContains(t, out, "ERROR")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// New stage settings update the pipeline in place.
	writeConfig(t, dir, fmt.Sprintf(codePipelineConfig, endpoint, "release.zip", "Package"))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "aws:CodePipeline.Pipeline.release will be updated in-place")
	assert.NotContains(t, out, "will be replaced")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	pl := pipeline()
	assert.Equal(t, "release.zip", pl.Stages[0].Actions[0].Configuration["S3ObjectKey"])
	assert.Equal(t, "Package", aws.ToString(pl.Stages[1].Name))
	out = mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// Changes made outside Picklr are drift, and apply restores them.
	pl.Stages[0].Actions[0].Configuration["S3ObjectKey"] = "hotfix.zip"
	_, err = client.UpdatePipeline(ctx, &codepipeline.UpdatePipelineInput{Pipeline: pl})
	require.NoError(t, err)
	out = mustRun(t, dir, "refresh")
	assert.Contains(t, out, "aws:CodePipeline.Pipeline.release: DRIFTED")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	assert.Equal(t, "release.zip", pipeline().Stages[0].Actions[0].Configuration["S3ObjectKey"])
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")
}
