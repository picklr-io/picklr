package docker

import (
	"bytes"
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/client"

	"github.com/picklr-io/picklr/internal/logging"
)

// Hook is a command run in a container with exec (postStart, preStop).
type Hook struct {
	Command     []string          `json:"command"`
	User        string            `json:"user,omitempty"`
	WorkingDir  string            `json:"workingDir,omitempty"`
	Environment map[string]string `json:"environment,omitempty"`
	Privileged  bool              `json:"privileged,omitempty"`
}

// hookOutputLines is how many lines of a failed hook's output its error
// shows.
const hookOutputLines = 10

// runHook runs h in the container and waits for it, failing with its exit
// code and the end of its output when it exits non-zero.
func (p *Provider) runHook(ctx context.Context, id string, h Hook) error {
	env := make([]string, 0, len(h.Environment))
	for k, v := range h.Environment {
		env = append(env, k+"="+v)
	}
	sort.Strings(env)
	created, err := p.client.ExecCreate(ctx, id, client.ExecCreateOptions{
		User:         h.User,
		Privileged:   h.Privileged,
		AttachStdout: true,
		AttachStderr: true,
		Env:          env,
		WorkingDir:   h.WorkingDir,
		Cmd:          h.Command,
	})
	if err != nil {
		return fmt.Errorf("failed to create exec for %q: %w", strings.Join(h.Command, " "), err)
	}
	attached, err := p.client.ExecAttach(ctx, created.ID, client.ExecAttachOptions{})
	if err != nil {
		return fmt.Errorf("failed to start %q: %w", strings.Join(h.Command, " "), err)
	}
	var out bytes.Buffer
	_, _ = stdcopy.StdCopy(&out, &out, attached.Reader)
	attached.Close()
	res, err := p.client.ExecInspect(ctx, created.ID, client.ExecInspectOptions{})
	if err != nil {
		return fmt.Errorf("failed to inspect %q: %w", strings.Join(h.Command, " "), err)
	}
	if res.ExitCode != 0 {
		msg := fmt.Sprintf("%q exited with code %d", strings.Join(h.Command, " "), res.ExitCode)
		if tail := lastLines(out.String(), hookOutputLines); tail != "" {
			msg += ":\n" + tail
		}
		return fmt.Errorf("%s", msg)
	}
	return nil
}

// runPreStop runs a container's preStop hooks before it is removed,
// logging failures: the container is removed regardless.
func (p *Provider) runPreStop(ctx context.Context, prior ContainerState) {
	for i, h := range prior.PreStop {
		if err := p.runHook(ctx, prior.ID, h); err != nil {
			logging.Logger().Warn("preStop hook failed", "container", prior.Name, "hook", i+1, "error", err)
		}
	}
}

// lastLines returns the last n lines of s, indented.
func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	if len(lines) == 1 && lines[0] == "" {
		return ""
	}
	return "  " + strings.Join(lines, "\n  ")
}
