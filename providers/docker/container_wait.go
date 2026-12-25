package docker

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
)

// defaultWaitTimeout is how long wait gives a container to become healthy.
const defaultWaitTimeout = time.Minute

// waitPollInterval is how often waitHealthy inspects the container.
var waitPollInterval = 500 * time.Millisecond

// waitHealthy waits until the container's healthcheck reports healthy, or,
// for a container without one, until it is running. It fails when the
// container stops, turns unhealthy, or timeout passes, saying why.
func (p *Provider) waitHealthy(ctx context.Context, id string, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	for {
		res, err := p.client.ContainerInspect(ctx, id, client.ContainerInspectOptions{})
		if err != nil {
			if ctx.Err() != nil {
				return fmt.Errorf("container not healthy after %s", timeout)
			}
			return fmt.Errorf("inspecting container: %w", err)
		}
		state := res.Container.State
		switch {
		case state == nil:
		case !state.Running && state.Status != container.StateCreated && state.Status != container.StateRestarting:
			return p.exitedError(id, state)
		case state.Health == nil:
			if state.Running {
				return nil
			}
		case state.Health.Status == container.Healthy:
			return nil
		case state.Health.Status == container.Unhealthy:
			return fmt.Errorf("container is unhealthy%s", lastProbe(state.Health))
		}
		select {
		case <-ctx.Done():
			status := "not running"
			if state != nil && state.Health != nil {
				status = string(state.Health.Status) + lastProbe(state.Health)
			}
			return fmt.Errorf("container not healthy after %s (%s)", timeout, status)
		case <-time.After(waitPollInterval):
		}
	}
}

// lastProbe describes the newest healthcheck result.
func lastProbe(h *container.Health) string {
	if h == nil || len(h.Log) == 0 {
		return ""
	}
	last := h.Log[len(h.Log)-1]
	out := strings.TrimSpace(last.Output)
	if out == "" {
		return fmt.Sprintf(": last probe exited %d", last.ExitCode)
	}
	return fmt.Sprintf(": last probe exited %d: %s", last.ExitCode, out)
}

// exitedError describes a container that stopped, with its exit code and
// the last lines of its output.
func (p *Provider) exitedError(id string, state *container.State) error {
	msg := fmt.Sprintf("container exited with code %d", state.ExitCode)
	if state.Error != "" {
		msg += ": " + state.Error
	}
	if logs := p.logTail(id, 10); logs != "" {
		msg += "\n" + logs
	}
	return fmt.Errorf("%s", msg)
}

// logTail returns the container's last lines of output, indented, or "" when
// they can't be read.
func (p *Provider) logTail(id string, lines int) string {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	rc, err := p.client.ContainerLogs(ctx, id, client.ContainerLogsOptions{
		ShowStdout: true, ShowStderr: true, Tail: fmt.Sprint(lines),
	})
	if err != nil {
		return ""
	}
	defer rc.Close()
	var out bytes.Buffer
	if _, err := stdcopy.StdCopy(&out, &out, rc); err != nil && out.Len() == 0 {
		return ""
	}
	var b strings.Builder
	for _, line := range strings.Split(strings.TrimRight(out.String(), "\n"), "\n") {
		if line != "" {
			b.WriteString("  " + line + "\n")
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

// mustRunDelay is how long after starting a container checkRunning looks at
// it, so a process that fails at once has exited by then.
var mustRunDelay = 500 * time.Millisecond

// checkRunning fails when the container is no longer running shortly after
// it started (or keeps restarting), with its exit code and output.
func (p *Provider) checkRunning(ctx context.Context, id string) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(mustRunDelay):
	}
	res, err := p.client.ContainerInspect(ctx, id, client.ContainerInspectOptions{})
	if err != nil {
		return fmt.Errorf("inspecting container: %w", err)
	}
	state := res.Container.State
	if state == nil || (state.Running && !state.Restarting) {
		return nil
	}
	return p.exitedError(id, state)
}

// removeFailed removes a container that started but failed wait or mustRun,
// so the next apply can create it again under the same name.
func (p *Provider) removeFailed(id string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_, _ = p.client.ContainerRemove(ctx, id, client.ContainerRemoveOptions{Force: true})
}
