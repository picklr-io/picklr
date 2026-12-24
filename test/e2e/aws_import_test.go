package e2e

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	"github.com/aws/aws-sdk-go-v2/service/kms"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// importConfig declares two buckets to import, the second with tags and
// versioning: %[1]s is the endpoint.
const importConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/S3.pkl"

aws {
  region = "us-east-1"
  endpoint = "%[1]s"
  accessKey = "test"
  secretKey = "test"

  buckets {
    new S3.Bucket { name = "missing"; bucket = "picklr-import-missing" }
    new S3.Bucket {
      name = "real"
      bucket = "picklr-import-real"
      versioning = true
      tags { ["team"] = "data" }
    }
  }
}
`

// TestImport_AWS checks that import looks the resource up (a missing one
// is an error), needs the resource in the configuration, and records the
// configured settings with live values laid over them: the next plan
// updates what differs in place instead of replacing the bucket.
func TestImport_AWS(t *testing.T) {
	endpoint := os.Getenv(awsEndpointEnv)
	if endpoint == "" {
		t.Skipf("set %s to an AWS emulator endpoint to run", awsEndpointEnv)
	}
	t.Setenv("PICKLR_STRICT_DECODE", "1")
	resetEmulator(t, endpoint)
	dir := t.TempDir()
	mustRun(t, dir, "init")
	writeConfig(t, dir, fmt.Sprintf(importConfig, endpoint))

	out, err := run(t, dir, "import", "aws:S3.Bucket.missing", "picklr-import-missing")
	require.Error(t, err)
	assert.Contains(t, out, "does not exist")
	out, err = run(t, dir, "import", "aws:S3.Bucket.other", "picklr-import-real")
	require.Error(t, err)
	assert.Contains(t, out, "isn't in the configuration")

	s3c := s3Client(t, endpoint)
	_, err = s3c.CreateBucket(context.Background(), &s3.CreateBucketInput{Bucket: aws.String("picklr-import-real")})
	require.NoError(t, err)
	mustRun(t, dir, "import", "aws:S3.Bucket.real", "picklr-import-real")
	out = mustRun(t, dir, "state", "show", "aws:S3.Bucket.real")
	assert.Contains(t, out, `name = "picklr-import-real"`)
	out = mustRun(t, dir, "state", "list")
	assert.NotContains(t, out, "missing")

	// The live bucket has no tags and no versioning: an in-place update.
	out = mustRun(t, dir, "plan", "--target", "aws:S3.Bucket.real")
	assert.Contains(t, out, "aws:S3.Bucket.real will be updated in-place")
	assert.NotContains(t, out, "replaced")
	mustRun(t, dir, "apply", "--auto-approve", "--target", "aws:S3.Bucket.real")
	out = mustRun(t, dir, "plan", "--target", "aws:S3.Bucket.real")
	assert.Contains(t, out, "No changes")
	tags, err := s3c.GetBucketTagging(context.Background(), &s3.GetBucketTaggingInput{Bucket: aws.String("picklr-import-real")})
	require.NoError(t, err)
	require.Len(t, tags.TagSet, 1)
	assert.Equal(t, "data", aws.ToString(tags.TagSet[0].Value))
	mustRun(t, dir, "destroy", "--auto-approve")
}

// s3Client returns an S3 client for the emulator.
func s3Client(t *testing.T, endpoint string) *s3.Client {
	t.Helper()
	cfg, err := config.LoadDefaultConfig(context.Background(), config.WithRegion("us-east-1"), config.WithBaseEndpoint(endpoint),
		config.WithCredentialsProvider(credentials.NewStaticCredentialsProvider("test", "test", "")))
	require.NoError(t, err)
	return s3.NewFromConfig(cfg, func(o *s3.Options) { o.UsePathStyle = true })
}

// TestImportEntries_AWS imports a bucket through an imports entry: the
// plan shows the import and the in-place update its missing tags need.
func TestImportEntries_AWS(t *testing.T) {
	endpoint := os.Getenv(awsEndpointEnv)
	if endpoint == "" {
		t.Skipf("set %s to an AWS emulator endpoint to run", awsEndpointEnv)
	}
	t.Setenv("PICKLR_STRICT_DECODE", "1")
	resetEmulator(t, endpoint)
	s3c := s3Client(t, endpoint)
	_, err := s3c.CreateBucket(context.Background(), &s3.CreateBucketInput{Bucket: aws.String("picklr-import-entry")})
	require.NoError(t, err)

	dir := t.TempDir()
	mustRun(t, dir, "init")
	writeConfig(t, dir, fmt.Sprintf(`amends "picklr:/Config.pkl"
import "picklr:/aws/S3.pkl"

aws {
  region = "us-east-1"
  endpoint = "%[1]s"
  accessKey = "test"
  secretKey = "test"
  buckets {
    new S3.Bucket { name = "entry"; bucket = "picklr-import-entry"; tags { ["team"] = "data" } }
  }
}
imports { new { to = "aws:S3.Bucket.entry"; id = "picklr-import-entry" } }
`, endpoint))
	out := mustRun(t, dir, "plan")
	assert.Contains(t, out, "aws:S3.Bucket.entry will be imported")
	assert.Contains(t, out, "aws:S3.Bucket.entry will be updated in-place")
	mustRun(t, dir, "apply", "--auto-approve")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")
	tags, err := s3c.GetBucketTagging(context.Background(), &s3.GetBucketTaggingInput{Bucket: aws.String("picklr-import-entry")})
	require.NoError(t, err)
	require.Len(t, tags.TagSet, 1)
	mustRun(t, dir, "destroy", "--auto-approve")
}

// TestImportOutputs_AWS imports a role, a queue and a key made outside
// Picklr and checks that references to their ARNs resolve.
func TestImportOutputs_AWS(t *testing.T) {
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
	trust := `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":{"Service":"lambda.amazonaws.com"},"Action":"sts:AssumeRole"}]}`
	_, err = iam.NewFromConfig(cfg).CreateRole(ctx, &iam.CreateRoleInput{RoleName: aws.String("picklr-imported-role"), AssumeRolePolicyDocument: aws.String(trust)})
	require.NoError(t, err)
	q, err := sqs.NewFromConfig(cfg).CreateQueue(ctx, &sqs.CreateQueueInput{QueueName: aws.String("picklr-imported-queue")})
	require.NoError(t, err)
	k, err := kms.NewFromConfig(cfg).CreateKey(ctx, &kms.CreateKeyInput{Description: aws.String("imported")})
	require.NoError(t, err)

	dir := t.TempDir()
	mustRun(t, dir, "init")
	writeConfig(t, dir, fmt.Sprintf(`amends "picklr:/Config.pkl"
import "picklr:/aws/IAM.pkl"
import "picklr:/aws/SQS.pkl"
import "picklr:/aws/KMS.pkl"

aws {
  region = "us-east-1"
  endpoint = "%[1]s"
  accessKey = "test"
  secretKey = "test"
  roles { new IAM.Role { name = "picklr-imported-role"; assumeRolePolicy = #"%[2]s"# } }
  queues { new SQS.Queue { name = "queue"; queueName = "picklr-imported-queue" } }
  keys { new KMS.Key { name = "key"; description = "imported" } }
}
imports {
  new { to = "aws:IAM.Role.picklr-imported-role"; id = "picklr-imported-role" }
  new { to = "aws:SQS.Queue.queue"; id = "%[3]s" }
  new { to = "aws:KMS.Key.key"; id = "%[4]s" }
}
outputs {
  ["role"] = "ptr://aws:IAM.Role/picklr-imported-role/arn"
  ["queue"] = "ptr://aws:SQS.Queue/queue/arn"
  ["key"] = "ptr://aws:KMS.Key/key/arn"
}
`, endpoint, trust, aws.ToString(q.QueueUrl), aws.ToString(k.KeyMetadata.KeyId)))
	mustRun(t, dir, "apply", "--auto-approve")
	for name, want := range map[string]string{
		"role":  "arn:aws:iam::",
		"queue": "arn:aws:sqs:us-east-1:",
		"key":   aws.ToString(k.KeyMetadata.Arn),
	} {
		out := mustRun(t, dir, "output", name)
		assert.Contains(t, out, want, name)
	}
	mustRun(t, dir, "destroy", "--auto-approve")
}
