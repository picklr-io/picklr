package docker

import (
	"bytes"
	"context"
	"fmt"
	"time"

	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
)

// maxRecordedLogs caps the output recorded in state for logs = true; longer
// output keeps its end.
const maxRecordedLogs = 64 << 10

// runToExit waits for a run-once (attach) container to exit, within
// waitTimeout (default defaultWaitTimeout). A non-zero exit code fails, with
// the last lines of output. It returns the exit code and, when withLogs is
// set, the container's output.
func (p *Provider) runToExit(ctx context.Context, id, waitTimeout string, withLogs bool) (int64, string, error) {
	timeout := defaultWaitTimeout
	if waitTimeout != "" {
		d, err := time.ParseDuration(waitTimeout)
		if err != nil {
			return 0, "", fmt.Errorf("invalid waitTimeout %q: %w", waitTimeout, err)
		}
		timeout = d
	}
	wctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	res := p.client.ContainerWait(wctx, id, client.ContainerWaitOptions{Condition: container.WaitConditionNotRunning})
	var code int64
	select {
	case r := <-res.Result:
		if r.Error != nil && r.Error.Message != "" {
			return 0, "", fmt.Errorf("waiting for the container to exit: %s", r.Error.Message)
		}
		code = r.StatusCode
	case err := <-res.Error:
		if wctx.Err() == context.DeadlineExceeded {
			msg := fmt.Sprintf("container still running after %s (raise waitTimeout for a longer run)", timeout)
			if logs := p.logTail(id, 10); logs != "" {
				msg += "\n" + logs
			}
			return 0, "", fmt.Errorf("%s", msg)
		}
		return 0, "", fmt.Errorf("waiting for the container to exit: %w", err)
	}
	if code != 0 {
		msg := fmt.Sprintf("container exited with code %d", code)
		if logs := p.logTail(id, 10); logs != "" {
			msg += "\n" + logs
		}
		return code, "", fmt.Errorf("%s", msg)
	}
	if !withLogs {
		return code, "", nil
	}
	return code, p.allLogs(ctx, id), nil
}

// allLogs returns the container's output (stdout and stderr interleaved),
// keeping the last maxRecordedLogs bytes.
func (p *Provider) allLogs(ctx context.Context, id string) string {
	rc, err := p.client.ContainerLogs(ctx, id, client.ContainerLogsOptions{ShowStdout: true, ShowStderr: true})
	if err != nil {
		return ""
	}
	defer rc.Close()
	var out bytes.Buffer
	_, _ = stdcopy.StdCopy(&out, &out, rc)
	b := out.Bytes()
	if len(b) > maxRecordedLogs {
		b = b[len(b)-maxRecordedLogs:]
	}
	return string(b)
}
