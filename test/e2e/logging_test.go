package e2e

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// --log-level debug logs the lock, state reads and writes and every
// provider call; an unknown level is an error.
func TestDebugLogging(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	writeConfig(t, dir, fmt.Sprintf(nullConfig, "1"))

	out := mustRun(t, dir, "--log-level", "debug", "apply", "--auto-approve")
	for _, want := range []string{
		`msg="state lock taken"`,
		`msg="state read" serial=0`,
		`msg="provider call" provider=null rpc=Plan type=null_resource action=CREATE resource=db`,
		`msg="provider call" provider=null rpc=Apply type=null_resource resource=app`,
		`msg="state written" serial=1 resources=2`,
		`msg="state lock released"`,
	} {
		assert.Contains(t, out, want)
	}

	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.NotContains(t, out, "level=DEBUG", "info is the default")

	out, err := run(t, dir, "--log-level", "verbose", "plan")
	require.Error(t, err)
	assert.Contains(t, out, `unknown log level "verbose"`)
}

// PICKLR_LOG_LEVEL sets the level when --log-level isn't given, and
// --log-file / PICKLR_LOG_FILE send the logs to a file as JSON lines.
func TestLogEnvAndFile(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	writeConfig(t, dir, fmt.Sprintf(nullConfig, "1"))

	out, err := runEnv(t, dir, []string{"PICKLR_LOG_LEVEL=debug"}, "plan")
	require.NoError(t, err, out)
	assert.Contains(t, out, `msg="provider call"`)
	out, err = runEnv(t, dir, []string{"PICKLR_LOG_LEVEL=debug"}, "--log-level", "info", "plan")
	require.NoError(t, err, out)
	assert.NotContains(t, out, "level=DEBUG", "the flag wins")

	logFile := filepath.Join(t.TempDir(), "ci", "picklr.jsonl")
	out, err = runEnv(t, dir, []string{"PICKLR_LOG_LEVEL=debug", "PICKLR_LOG_FILE=" + logFile}, "apply", "--auto-approve")
	require.NoError(t, err, out)
	assert.NotContains(t, out, "level=DEBUG", "logs went to the file")
	data, err := os.ReadFile(logFile)
	require.NoError(t, err)
	var sawApply bool
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var entry map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &entry), line)
		if entry["msg"] == "provider call" && entry["rpc"] == "Apply" {
			sawApply = true
		}
	}
	assert.True(t, sawApply)

	other := filepath.Join(dir, "flag.jsonl")
	mustRun(t, dir, "--log-level", "debug", "--log-file", "flag.jsonl", "plan")
	assert.FileExists(t, other)

	_, err = runEnv(t, dir, []string{"PICKLR_LOG_LEVEL=chatty"}, "plan")
	require.Error(t, err)
}
