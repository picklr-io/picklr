package e2e

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// migrateAWSConfig configures the bucket Terraform made: %[1]s is the
// endpoint.
const migrateAWSConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/S3.pkl"

aws {
  region = "us-east-1"
  endpoint = "%[1]s"
  accessKey = "test"
  secretKey = "test"

  buckets {
    new S3.Bucket { name = "logs"; bucket = "picklr-migrate-logs" }
  }
}
`

const migrateAWSState = `{"version":4,"serial":7,"lineage":"tf","resources":[
{"mode":"managed","type":"aws_s3_bucket","name":"logs","provider":"provider[\"registry.terraform.io/hashicorp/aws\"]","instances":[{"attributes":{"id":"picklr-migrate-logs","bucket":"picklr-migrate-logs","arn":"arn:aws:s3:::picklr-migrate-logs"}}]}
]}`

// TestMigrateFromTerraform_AWS checks that a migrated AWS resource the
// configuration matches plans no changes. It used to be recorded without
// inputs, which AWS plans as a replacement.
func TestMigrateFromTerraform_AWS(t *testing.T) {
	endpoint := os.Getenv(awsEndpointEnv)
	if endpoint == "" {
		t.Skipf("set %s to an AWS emulator endpoint to run", awsEndpointEnv)
	}
	t.Setenv("PICKLR_STRICT_DECODE", "1")
	resetEmulator(t, endpoint)
	dir := t.TempDir()
	mustRun(t, dir, "init")
	writeConfig(t, dir, fmt.Sprintf(migrateAWSConfig, endpoint))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "terraform.tfstate"), []byte(migrateAWSState), 0o644))

	_, err := s3Client(t, endpoint).CreateBucket(context.Background(), &s3.CreateBucketInput{Bucket: aws.String("picklr-migrate-logs")})
	require.NoError(t, err)

	mustRun(t, dir, "migrate-from-terraform")
	out := mustRun(t, dir, "refresh")
	assert.Contains(t, out, "0 drifted, 0 deleted")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")
	assert.NotContains(t, out, "replaced")
}
