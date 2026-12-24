package e2e

import (
	"fmt"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const awsLoggingConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/S3.pkl"

aws {
  region = "us-east-1"
  endpoint = "%[1]s"
  accessKey = "test"
  secretKey = "test"
  buckets {
    new S3.Bucket { name = "logs"; bucket = "picklr-call-logging" }
    new S3.Bucket { name = "missing"; bucket = "picklr-call-logging-missing" }
  }
}
`

// --log-level debug logs every AWS API call with its status, including
// failed ones; credentials never appear.
func TestAWSCallLogging(t *testing.T) {
	endpoint := os.Getenv(awsEndpointEnv)
	if endpoint == "" {
		t.Skipf("set %s to an AWS emulator endpoint to run", awsEndpointEnv)
	}
	t.Setenv("PICKLR_STRICT_DECODE", "1")
	resetEmulator(t, endpoint)
	dir := t.TempDir()
	mustRun(t, dir, "init")
	writeConfig(t, dir, fmt.Sprintf(awsLoggingConfig, endpoint))

	out := mustRun(t, dir, "--log-level", "debug", "apply", "--auto-approve", "--target", "aws:S3.Bucket.logs")
	assert.Contains(t, out, `msg="aws api call" service=S3 operation=CreateBucket status=200`)
	assert.NotContains(t, out, "secretKey")

	out, err := run(t, dir, "--log-level", "debug", "import", "aws:S3.Bucket.missing", "picklr-call-logging-missing")
	require.Error(t, err)
	assert.Contains(t, out, `msg="aws api call" service=S3 operation=HeadBucket status=404`)

	out = mustRun(t, dir, "destroy", "--auto-approve")
	assert.NotContains(t, out, "aws api call", "only at debug level")
}
