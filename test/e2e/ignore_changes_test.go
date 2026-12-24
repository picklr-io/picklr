package e2e

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestIgnoreChanges checks that a change to an ignored attribute doesn't
// replace a null resource.
func TestIgnoreChanges(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	cfg := `amends "picklr:/Config.pkl"
import "picklr:/null/Resource.pkl" as Null

resources {
  new Null.Resource {
    name = "a"
    triggers { ["v"] = "%s" }
    lifecycle { ignoreChanges { "triggers" } }
  }
}
`
	writeConfig(t, dir, fmt.Sprintf(cfg, "1"))
	mustRun(t, dir, "apply", "--auto-approve")
	writeConfig(t, dir, fmt.Sprintf(cfg, "2"))
	out := mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")
}

// ignoreChangesConfig: %[1]s endpoint, %[2]s bucket name, %[3]s team tag,
// %[4]t versioning, %[5]s the ignored attributes.
const ignoreChangesConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/S3.pkl"

aws {
  region = "us-east-1"
  endpoint = "%[1]s"
  accessKey = "test"
  secretKey = "test"
  buckets {
    new S3.Bucket {
      name = "data"
      bucket = "%[2]s"
      versioning = %[4]t
      tags { ["team"] = "%[3]s" }
      lifecycle { ignoreChanges { %[5]s } }
    }
  }
}
`

// TestIgnoreChanges_AWS checks that ignored attributes keep their recorded
// values: next to a real change they aren't applied, alone (even one that
// would force a replacement) they plan no change, and drift refresh finds
// in them is left alone.
func TestIgnoreChanges_AWS(t *testing.T) {
	endpoint := os.Getenv(awsEndpointEnv)
	if endpoint == "" {
		t.Skipf("set %s to an AWS emulator endpoint to run", awsEndpointEnv)
	}
	t.Setenv("PICKLR_STRICT_DECODE", "1")
	resetEmulator(t, endpoint)
	dir := t.TempDir()
	mustRun(t, dir, "init")
	const bucket = "picklr-ignore-changes"
	write := func(name, team string, versioning bool, ignored string) {
		writeConfig(t, dir, fmt.Sprintf(ignoreChangesConfig, endpoint, name, team, versioning, ignored))
	}
	ctx := context.Background()
	s3c := s3Client(t, endpoint)
	liveTeam := func() string {
		out, err := s3c.GetBucketTagging(ctx, &s3.GetBucketTaggingInput{Bucket: aws.String(bucket)})
		require.NoError(t, err)
		for _, tag := range out.TagSet {
			if aws.ToString(tag.Key) == "team" {
				return aws.ToString(tag.Value)
			}
		}
		return ""
	}

	write(bucket, "a", false, `"tags"`)
	mustRun(t, dir, "apply", "--auto-approve")
	assert.Equal(t, "a", liveTeam())

	// A tag change next to a real one: only versioning is applied.
	write(bucket, "b", true, `"tags"`)
	out := mustRun(t, dir, "plan")
	assert.Contains(t, out, "will be updated in-place")
	assert.Contains(t, out, "versioning")
	assert.NotContains(t, out, "tags")
	mustRun(t, dir, "apply", "--auto-approve")
	assert.Equal(t, "a", liveTeam())
	v, err := s3c.GetBucketVersioning(ctx, &s3.GetBucketVersioningInput{Bucket: aws.String(bucket)})
	require.NoError(t, err)
	assert.Equal(t, s3types.BucketVersioningStatusEnabled, v.Status)

	// A new bucket name would replace the bucket; ignored, nothing changes.
	write("picklr-ignore-changes-renamed", "b", true, `"tags"; "bucket"`)
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// Tags changed outside Picklr stay as they are.
	_, err = s3c.PutBucketTagging(ctx, &s3.PutBucketTaggingInput{
		Bucket:  aws.String(bucket),
		Tagging: &s3types.Tagging{TagSet: []s3types.Tag{{Key: aws.String("team"), Value: aws.String("c")}}},
	})
	require.NoError(t, err)
	mustRun(t, dir, "refresh")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")
	mustRun(t, dir, "apply", "--auto-approve")
	assert.Equal(t, "c", liveTeam())

	mustRun(t, dir, "destroy", "--auto-approve")
}
