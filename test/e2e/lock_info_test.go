package e2e

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// holdLock starts an apply of a slow resource and returns once it holds
// the lock; the returned function waits for it to finish.
func holdLock(t *testing.T, dir string, env ...string) func() {
	t.Helper()
	cmd := exec.Command(picklrBin, "--no-color", "apply", "--auto-approve")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	stdout, err := cmd.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, cmd.Start())
	scanner := bufio.NewScanner(stdout)
	for scanner.Scan() {
		if strings.Contains(scanner.Text(), ": Creating...") {
			break
		}
	}
	return func() {
		for scanner.Scan() {
		}
		require.NoError(t, cmd.Wait())
	}
}

func lockInfo(t *testing.T, dir string, env ...string) map[string]any {
	t.Helper()
	out, err := runStdoutEnv(t, dir, env, "state", "lock-info", "--json")
	require.NoError(t, err, out)
	var r map[string]any
	require.NoError(t, json.Unmarshal([]byte(out), &r), out)
	return r
}

const slowNullConfig = `amends "picklr:/Config.pkl"
import "picklr:/null/Resource.pkl" as Null

resources {
  new Null.Resource { name = "slow"; delay = 2.s; triggers { ["v"] = "%s" } }
}
`

// TestStateLockInfo checks lock-info for the local backend.
func TestStateLockInfo(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	writeConfig(t, dir, fmt.Sprintf(slowNullConfig, "1"))

	r := lockInfo(t, dir)
	assert.Equal(t, false, r["locked"])
	assert.Equal(t, "default", r["workspace"])
	mustRun(t, dir, "state", "lock-info", "--check")

	wait := holdLock(t, dir)
	r = lockInfo(t, dir)
	assert.Equal(t, true, r["locked"])
	assert.NotEmpty(t, r["id"])
	assert.Contains(t, r["who"], "pid")
	assert.NotEqual(t, true, r["stale"])
	out, err := run(t, dir, "state", "lock-info", "--check")
	require.Error(t, err)
	assert.Contains(t, out, "is locked")
	assert.Contains(t, out, "picklr force-unlock "+r["id"].(string))
	wait()

	assert.Equal(t, false, lockInfo(t, dir)["locked"])
}

// TestRemoteState_S3LockInfo checks lock-info for the S3 lock object.
func TestRemoteState_S3LockInfo(t *testing.T) {
	endpoint := os.Getenv(awsEndpointEnv)
	if endpoint == "" {
		t.Skipf("set %s to an AWS emulator endpoint to run", awsEndpointEnv)
	}
	resetEmulator(t, endpoint)
	env := []string{"AWS_ACCESS_KEY_ID=test", "AWS_SECRET_ACCESS_KEY=test"}
	createLockfileBucket(t, endpoint)

	dir := t.TempDir()
	slow := strings.Replace(s3LockfileConfig, `name = "db";`, `name = "db"; delay = 2.s;`, 1)
	writeConfig(t, dir, fmt.Sprintf(slow, endpoint, "1"))
	r := lockInfo(t, dir, env...)
	assert.Equal(t, false, r["locked"])
	assert.Equal(t, "s3://picklr-lockfile/team/state.pkl.lock", r["where"])

	wait := holdLock(t, dir, env...)
	r = lockInfo(t, dir, env...)
	assert.Equal(t, true, r["locked"])
	assert.NotEmpty(t, r["id"])
	wait()
	assert.Equal(t, false, lockInfo(t, dir, env...)["locked"])
}

// createLockfileBucket creates the bucket s3LockfileConfig uses.
func createLockfileBucket(t *testing.T, endpoint string) {
	t.Helper()
	ctx := context.Background()
	cfg, err := config.LoadDefaultConfig(ctx,
		config.WithRegion("us-east-1"),
		config.WithBaseEndpoint(endpoint),
		config.WithCredentialsProvider(credentials.NewStaticCredentialsProvider("test", "test", "")),
	)
	require.NoError(t, err)
	_, err = s3.NewFromConfig(cfg, func(o *s3.Options) { o.UsePathStyle = true }).
		CreateBucket(ctx, &s3.CreateBucketInput{Bucket: aws.String("picklr-lockfile")})
	require.NoError(t, err)
}

// TestLockTimeoutEnv checks PICKLR_LOCK_TIMEOUT.
func TestLockTimeoutEnv(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	writeConfig(t, dir, fmt.Sprintf(nullConfig, "v1"))
	host, err := os.Hostname()
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".picklr", "state.pkl.lock"),
		[]byte(fmt.Sprintf("id=held\npid=%d\nhost=%s\n", os.Getpid(), host)), 0o600))

	out, err := runEnv(t, dir, []string{"PICKLR_LOCK_TIMEOUT=300ms"}, "apply", "--auto-approve")
	require.Error(t, err)
	assert.Contains(t, out, "waiting up to 300ms")
	assert.Contains(t, out, "state is locked")

	out, err = runEnv(t, dir, []string{"PICKLR_LOCK_TIMEOUT=soon"}, "plan")
	require.Error(t, err)
	assert.Contains(t, out, "PICKLR_LOCK_TIMEOUT must be a duration")
}
