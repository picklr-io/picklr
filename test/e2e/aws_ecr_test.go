package e2e

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/ecr"
	"github.com/aws/aws-sdk-go-v2/service/ecr/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ecrConfig is a repository: %[1]s is the emulator endpoint and %[2]s its
// settings.
const ecrConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/ECR.pkl"

aws {
  region = "us-east-1"
  endpoint = "%[1]s"
  accessKey = "test"
  secretKey = "test"

  repositories {
    new ECR.Repository {
      name = "app"
      repositoryName = "picklr-app"
      %[2]s
    }
  }
}
`

const expireUntagged = `{"rules":[{"rulePriority":1,"selection":{"tagStatus":"untagged","countType":"sinceImagePushed","countUnit":"days","countNumber":%d},"action":{"type":"expire"}}]}`

// TestECRRepository_AWS changes a repository's settings, lifecycle policy and
// tags in place, and checks a change made outside Picklr is drift that apply
// undoes.
func TestECRRepository_AWS(t *testing.T) {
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
	ecrc := ecr.NewFromConfig(cfg)
	repo := func() types.Repository {
		out, err := ecrc.DescribeRepositories(ctx, &ecr.DescribeRepositoriesInput{RepositoryNames: []string{"picklr-app"}})
		require.NoError(t, err)
		return out.Repositories[0]
	}
	tags := func(arn string) map[string]string {
		out, err := ecrc.ListTagsForResource(ctx, &ecr.ListTagsForResourceInput{ResourceArn: &arn})
		require.NoError(t, err)
		m := map[string]string{}
		for _, tg := range out.Tags {
			m[aws.ToString(tg.Key)] = aws.ToString(tg.Value)
		}
		return m
	}
	policy := func(days int) string {
		return fmt.Sprintf("lifecyclePolicy = #\"%s\"#", fmt.Sprintf(expireUntagged, days))
	}

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(ecrConfig, endpoint, `tags { ["team"] = "web" }`))
	mustRun(t, dir, "apply", "--auto-approve")
	t.Cleanup(func() { _, _ = run(t, dir, "destroy", "--auto-approve") })
	arn := aws.ToString(repo().RepositoryArn)
	assert.Equal(t, map[string]string{"team": "web"}, tags(arn))
	out := mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	assert.NotContains(t, out, "ERROR")

	// Mutability, scanning, lifecycle policy and tags change in place.
	writeConfig(t, dir, fmt.Sprintf(ecrConfig, endpoint, `imageTagMutability = "IMMUTABLE"
      scanOnPush = true
      `+policy(14)+`
      tags { ["team"] = "platform" }`))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "aws:ECR.Repository.app will be updated in-place")
	assert.NotContains(t, out, "will be replaced")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	r := repo()
	assert.Equal(t, arn, aws.ToString(r.RepositoryArn))
	assert.Equal(t, types.ImageTagMutabilityImmutable, r.ImageTagMutability)
	assert.True(t, r.ImageScanningConfiguration.ScanOnPush)
	assert.Equal(t, map[string]string{"team": "platform"}, tags(arn))
	pol, err := ecrc.GetLifecyclePolicy(ctx, &ecr.GetLifecyclePolicyInput{RepositoryName: aws.String("picklr-app")})
	require.NoError(t, err)
	assert.JSONEq(t, fmt.Sprintf(expireUntagged, 14), aws.ToString(pol.LifecyclePolicyText))
	out = mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// A change made outside Picklr is drift, and apply undoes it.
	_, err = ecrc.PutImageTagMutability(ctx, &ecr.PutImageTagMutabilityInput{RepositoryName: aws.String("picklr-app"),
		ImageTagMutability: types.ImageTagMutabilityMutable})
	require.NoError(t, err)
	out = mustRun(t, dir, "refresh")
	assert.Contains(t, out, "aws:ECR.Repository.app: DRIFTED")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	assert.Equal(t, types.ImageTagMutabilityImmutable, repo().ImageTagMutability)

	// Removing the lifecycle policy deletes it.
	writeConfig(t, dir, fmt.Sprintf(ecrConfig, endpoint, `imageTagMutability = "IMMUTABLE"
      scanOnPush = true
      tags { ["team"] = "platform" }`))
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	_, err = ecrc.GetLifecyclePolicy(ctx, &ecr.GetLifecyclePolicyInput{RepositoryName: aws.String("picklr-app")})
	assert.Error(t, err)
}
