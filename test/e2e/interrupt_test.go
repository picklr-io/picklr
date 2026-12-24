package e2e

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// slowConfig creates fast, then slow (which takes 3s), then last.
const slowConfig = `amends "picklr:/Config.pkl"
import "picklr:/null/Resource.pkl" as Null

resources {
  new Null.Resource { name = "fast"; triggers { ["v"] = "1" } }
  new Null.Resource { name = "slow"; dependsOn { "fast" }; delay = 3.s; triggers { ["v"] = "1" } }
  new Null.Resource { name = "last"; dependsOn { "slow" }; triggers { ["v"] = "1" } }
}
`

// interruptApply starts apply, sends signals SIGINTs once slow starts, and
// returns its output, error and how long it ran after the first signal.
func interruptApply(t *testing.T, dir string, signals int) (string, error, time.Duration) {
	t.Helper()
	cmd := exec.Command(picklrBin, "--no-color", "apply", "--auto-approve")
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, cmd.Start())

	var out strings.Builder
	scanner := bufio.NewScanner(stdout)
	started := false
	for scanner.Scan() {
		line := scanner.Text()
		out.WriteString(line + "\n")
		if strings.Contains(line, "null_resource.slow: Creating...") {
			started = true
			break
		}
	}
	require.True(t, started, out.String())
	sent := time.Now()
	for i := 0; i < signals; i++ {
		require.NoError(t, cmd.Process.Signal(syscall.SIGINT))
		time.Sleep(200 * time.Millisecond)
	}
	rest, _ := io.ReadAll(stdout)
	out.Write(rest)
	err = cmd.Wait()
	return out.String() + stderr.String(), err, time.Since(sent)
}

// TestInterruptApply checks that one Ctrl-C lets the change in progress
// finish, records it in state and releases the lock, and that the next
// apply makes the rest.
func TestInterruptApply(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	writeConfig(t, dir, slowConfig)

	out, err, _ := interruptApply(t, dir, 1)
	require.Error(t, err, out)
	assert.Contains(t, out, "Interrupt received")
	assert.Contains(t, out, "null_resource.slow: Creation complete")
	assert.Contains(t, out, "interrupted")
	assert.NotContains(t, out, "null_resource.last: Creating")
	assert.NoFileExists(t, filepath.Join(dir, ".picklr", "state.pkl.lock"), "lock released")

	list := mustRun(t, dir, "state", "list")
	assert.Contains(t, list, "null_resource.fast")
	assert.Contains(t, list, "null_resource.slow")
	assert.NotContains(t, list, "null_resource.last")

	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "1 added")
}

// TestInterruptApplyTwice checks that a second Ctrl-C cancels the change
// in progress, and that state and the lock are still handled.
func TestInterruptApplyTwice(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	writeConfig(t, dir, slowConfig)

	out, err, took := interruptApply(t, dir, 2)
	require.Error(t, err, out)
	assert.Contains(t, out, "Second interrupt")
	assert.Less(t, took, 2500*time.Millisecond, "didn't wait for the slow resource")
	assert.NoFileExists(t, filepath.Join(dir, ".picklr", "state.pkl.lock"), "lock released")

	list := mustRun(t, dir, "state", "list")
	assert.Contains(t, list, "null_resource.fast")
	assert.NotContains(t, list, "null_resource.slow")

	_, err = os.Stat(filepath.Join(dir, ".picklr", "state.pkl"))
	require.NoError(t, err)
}

// TestKilledApplyKeepsCompletedChanges checks that state is saved as each
// change completes, so killing apply outright loses only the change in
// progress, and that the dead process's lock doesn't block the next run.
func TestKilledApplyKeepsCompletedChanges(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	writeConfig(t, dir, slowConfig)

	cmd := exec.Command(picklrBin, "--no-color", "apply", "--auto-approve")
	cmd.Dir = dir
	stdout, err := cmd.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, cmd.Start())
	scanner := bufio.NewScanner(stdout)
	for scanner.Scan() {
		if strings.Contains(scanner.Text(), "null_resource.slow: Creating...") {
			break
		}
	}
	require.NoError(t, cmd.Process.Kill())
	_ = cmd.Wait()

	list := mustRun(t, dir, "state", "list")
	assert.Contains(t, list, "null_resource.fast", "saved before the kill")
	assert.NotContains(t, list, "null_resource.slow")

	out := mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "2 added")
	assert.NotContains(t, out, "null_resource.fast: Creating")
}

// TestInterruptLockWait checks that Ctrl-C stops a command waiting for the
// lock at once.
func TestInterruptLockWait(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	writeConfig(t, dir, fmt.Sprintf(nullConfig, "v1"))
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".picklr", "state.pkl.lock"),
		[]byte(fmt.Sprintf("id=held\npid=%d\nhost=%s\n", os.Getpid(), hostname(t))), 0o600))

	cmd := exec.Command(picklrBin, "--no-color", "apply", "--auto-approve", "--lock-timeout", "1m")
	cmd.Dir = dir
	out := &syncBuffer{}
	cmd.Stdout, cmd.Stderr = out, out
	require.NoError(t, cmd.Start())
	deadline := time.Now().Add(20 * time.Second)
	for !strings.Contains(out.String(), "waiting up to") && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	require.Contains(t, out.String(), "waiting up to")
	sent := time.Now()
	require.NoError(t, cmd.Process.Signal(syscall.SIGINT))
	require.Error(t, cmd.Wait())
	assert.Less(t, time.Since(sent), 3*time.Second)
	assert.Contains(t, out.String(), "Interrupted.")
	assert.Contains(t, out.String(), "stopped waiting for the state lock")
	assert.FileExists(t, filepath.Join(dir, ".picklr", "state.pkl.lock"), "another process's lock is left alone")
}

func hostname(t *testing.T) string {
	t.Helper()
	h, err := os.Hostname()
	require.NoError(t, err)
	return h
}

// syncBuffer is a bytes.Buffer safe to read while a process writes to it.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
