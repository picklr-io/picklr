package e2e

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// runStdout runs picklr and returns stdout alone, so it can be parsed.
func runStdout(t *testing.T, dir string, args ...string) (string, string, error) {
	t.Helper()
	cmd := exec.Command(picklrBin, append([]string{"--no-color"}, args...)...)
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	return stdout.String(), stderr.String(), err
}

// jsonLines parses every line of out as a JSON object.
func jsonLines(t *testing.T, out string) []map[string]any {
	t.Helper()
	var events []map[string]any
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		var e map[string]any
		require.NoError(t, json.Unmarshal(sc.Bytes(), &e), "not a JSON line: %q\nin:\n%s", sc.Text(), out)
		require.NotEmpty(t, e["timestamp"])
		events = append(events, e)
	}
	require.NotEmpty(t, events, "no events")
	return events
}

// eventsFor returns the status of every resource event for an address.
func eventsFor(events []map[string]any, address string) []string {
	var statuses []string
	for _, e := range events {
		if e["type"] == "resource" && e["address"] == address {
			statuses = append(statuses, e["status"].(string))
		}
	}
	return statuses
}

// TestJSONEvents checks that apply and destroy --json-events print only
// JSON lines: a start, events for every resource, and a result, also when
// the run fails.
func TestJSONEvents(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	writeConfig(t, dir, fmt.Sprintf(nullConfig, "1"))

	out, _, err := runStdout(t, dir, "apply", "--json-events")
	require.Error(t, err, "--json-events needs --auto-approve like --json")

	_, stderr, err := runStdout(t, dir, "apply", "--json", "--json-events", "--auto-approve")
	require.Error(t, err)
	assert.Contains(t, stderr, "--json and --json-events can't be used together")

	out, stderr, err = runStdout(t, dir, "apply", "--json-events", "--auto-approve")
	require.NoError(t, err, stderr)
	events := jsonLines(t, out)
	first, last := events[0], events[len(events)-1]
	assert.Equal(t, "start", first["type"])
	assert.Equal(t, "apply", first["command"])
	assert.EqualValues(t, 2, first["changes"])
	assert.Equal(t, []string{"started", "completed"}, eventsFor(events, "null_resource.db"))
	assert.Equal(t, []string{"started", "completed"}, eventsFor(events, "null_resource.app"))
	for _, e := range events {
		if e["type"] == "resource" && e["status"] == "completed" {
			assert.Equal(t, "CREATE", e["action"])
			assert.Contains(t, e, "duration_ms")
		}
	}
	assert.Equal(t, "result", last["type"])
	assert.Equal(t, "succeeded", last["status"])
	assert.EqualValues(t, 2, last["summary"].(map[string]any)["create"])
	assert.EqualValues(t, 2, last["resources"])
	assert.Contains(t, last["outputs"], "greeting")

	// Nothing to do: still a result line.
	out, stderr, err = runStdout(t, dir, "apply", "--json-events", "--auto-approve")
	require.NoError(t, err, stderr)
	events = jsonLines(t, out)
	require.Len(t, events, 1)
	assert.Equal(t, "succeeded", events[0]["status"])

	// A failed apply ends with a failed result naming the error.
	fail := t.TempDir()
	mustRun(t, fail, "init")
	writeConfig(t, fail, failingConfig)
	out, _, err = runStdout(t, fail, "apply", "--json-events", "--auto-approve")
	require.Error(t, err)
	events = jsonLines(t, out)
	assert.Equal(t, []string{"started", "completed"}, eventsFor(events, "null_resource.db"))
	assert.Contains(t, eventsFor(events, "null_resource.app"), "failed")
	for _, e := range events {
		if e["type"] == "resource" && e["status"] == "failed" {
			assert.Contains(t, e["error"], "nope")
		}
	}
	last = events[len(events)-1]
	assert.Equal(t, "result", last["type"])
	assert.Equal(t, "failed", last["status"])
	assert.Contains(t, last["error"], "apply failed")

	// destroy streams the same way.
	out, stderr, err = runStdout(t, dir, "destroy", "--json-events", "--auto-approve")
	require.NoError(t, err, stderr)
	events = jsonLines(t, out)
	assert.Equal(t, "destroy", events[0]["command"])
	assert.Equal(t, []string{"started", "completed"}, eventsFor(events, "null_resource.app"))
	last = events[len(events)-1]
	assert.Equal(t, "succeeded", last["status"])
	assert.EqualValues(t, 2, last["summary"].(map[string]any)["delete"])

	// An empty state is a result too, for --json as well.
	out, stderr, err = runStdout(t, dir, "destroy", "--json-events", "--auto-approve")
	require.NoError(t, err, stderr)
	assert.Len(t, jsonLines(t, out), 1)
	out, stderr, err = runStdout(t, dir, "destroy", "--json", "--auto-approve")
	require.NoError(t, err, stderr)
	var doc map[string]any
	require.NoError(t, json.Unmarshal([]byte(out), &doc), out)
	assert.EqualValues(t, 0, doc["resources"])
}
