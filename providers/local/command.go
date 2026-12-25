package local

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strings"
	"time"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

// defaultRunTimeout is how long a command may run unless runTimeout says.
const defaultRunTimeout = 10 * time.Minute

// maxStdout caps the output recorded in state; longer output keeps its end.
const maxStdout = 64 << 10

// CommandConfig is a local_command's configuration.
type CommandConfig struct {
	Command        []string          `json:"command"`
	Environment    map[string]string `json:"environment"`
	WorkingDir     string            `json:"workingDir"`
	DestroyCommand []string          `json:"destroyCommand"`
	Triggers       map[string]string `json:"triggers"`
	RunTimeout     string            `json:"runTimeout"`
}

// CommandState records the run, and what destroy needs to run the destroy
// command.
type CommandState struct {
	ExitCode       int               `json:"exit_code"`
	Stdout         string            `json:"stdout"`
	DestroyCommand []string          `json:"destroy_command,omitempty"`
	Environment    map[string]string `json:"environment,omitempty"`
	WorkingDir     string            `json:"working_dir,omitempty"`
	RunTimeout     string            `json:"run_timeout,omitempty"`
}

// commandError is a failed command. It is permanent: the engine must not
// retry it because its output happens to mention a timeout.
type commandError struct{ msg string }

func (e *commandError) Error() string   { return e.msg }
func (e *commandError) Permanent() bool { return true }

func applyCommand(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	if req.DesiredConfigJson == nil {
		var prior CommandState
		if err := json.Unmarshal(req.PriorStateJson, &prior); err != nil {
			return nil, fmt.Errorf("failed to unmarshal prior state: %w", err)
		}
		if len(prior.DestroyCommand) > 0 {
			if _, err := run(ctx, prior.DestroyCommand, prior.Environment, prior.WorkingDir, prior.RunTimeout); err != nil {
				return nil, fmt.Errorf("destroy command: %w", err)
			}
		}
		return &pb.ApplyResponse{}, nil
	}
	var desired CommandConfig
	if err := json.Unmarshal(req.DesiredConfigJson, &desired); err != nil {
		return nil, fmt.Errorf("failed to unmarshal config: %w", err)
	}
	state := CommandState{
		DestroyCommand: desired.DestroyCommand,
		Environment:    desired.Environment,
		WorkingDir:     desired.WorkingDir,
		RunTimeout:     desired.RunTimeout,
	}
	if len(req.PriorStateJson) > 0 {
		// Only destroyCommand changes in place: keep the recorded run.
		var prior CommandState
		if err := json.Unmarshal(req.PriorStateJson, &prior); err != nil {
			return nil, fmt.Errorf("failed to unmarshal prior state: %w", err)
		}
		state.ExitCode, state.Stdout = prior.ExitCode, prior.Stdout
	} else {
		stdout, err := run(ctx, desired.Command, desired.Environment, desired.WorkingDir, desired.RunTimeout)
		if err != nil {
			return nil, err
		}
		state.Stdout = stdout
	}
	b, _ := json.Marshal(state)
	return &pb.ApplyResponse{NewStateJson: b}, nil
}

// run runs argv with the extra environment in dir, within the timeout, and
// returns its trimmed stdout. A failure or non-zero exit is a commandError
// with the last lines of stderr.
func run(ctx context.Context, argv []string, env map[string]string, dir, timeout string) (string, error) {
	limit := defaultRunTimeout
	if timeout != "" {
		d, err := time.ParseDuration(timeout)
		if err != nil {
			return "", fmt.Errorf("invalid runTimeout %q: %w", timeout, err)
		}
		limit = d
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = dir
	cmd.Env = os.Environ()
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		cmd.Env = append(cmd.Env, k+"="+env[k])
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	name := strings.Join(argv, " ")
	if ctx.Err() == context.DeadlineExceeded {
		return "", &commandError{fmt.Sprintf("%s: still running after %s (raise runTimeout)%s", name, limit, tail(stderr.String()))}
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return "", &commandError{fmt.Sprintf("%s: exited with code %d%s", name, exit.ExitCode(), tail(stderr.String()))}
	}
	if err != nil {
		return "", &commandError{fmt.Sprintf("%s: %v", name, err)}
	}
	out := strings.TrimRight(stdout.String(), "\n")
	if len(out) > maxStdout {
		out = out[len(out)-maxStdout:]
	}
	return out, nil
}

// tail is the last lines of s, indented on lines of their own, or "".
func tail(s string) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > 10 {
		lines = lines[len(lines)-10:]
	}
	if len(lines) == 1 && lines[0] == "" {
		return ""
	}
	return "\n  " + strings.Join(lines, "\n  ")
}
