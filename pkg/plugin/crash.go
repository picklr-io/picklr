package plugin

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	goplugin "github.com/hashicorp/go-plugin"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/picklr-io/picklr/pkg/proto/provider"
)

// stderrLinesKept is how many of a plugin's last stderr lines an
// ExitedError carries.
const stderrLinesKept = 20

// ExitedError reports a call that failed because the plugin process exited,
// with the last lines it wrote to stderr (a panic's stack, usually).
type ExitedError struct {
	Path   string
	RPC    string
	Stderr []string
	Err    error
}

func (e *ExitedError) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "provider plugin %s exited unexpectedly during %s", e.Path, e.RPC)
	if len(e.Stderr) == 0 {
		b.WriteString(" (it wrote nothing to stderr)")
		return b.String()
	}
	b.WriteString("; the last lines it wrote to stderr:")
	for _, line := range e.Stderr {
		b.WriteString("\n    ")
		b.WriteString(line)
	}
	return b.String()
}

func (e *ExitedError) Unwrap() error { return e.Err }

// stderrTail keeps the last lines written to it.
type stderrTail struct {
	mu      sync.Mutex
	lines   []string
	partial string
}

func (t *stderrTail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	text := t.partial + string(p)
	parts := strings.Split(text, "\n")
	t.partial = parts[len(parts)-1]
	for _, line := range parts[:len(parts)-1] {
		line = strings.TrimRight(line, "\r")
		if strings.HasPrefix(line, `{"@level"`) {
			continue // go-plugin's own structured log lines
		}
		t.lines = append(t.lines, line)
	}
	if n := len(t.lines) - stderrLinesKept; n > 0 {
		t.lines = append([]string(nil), t.lines[n:]...)
	}
	return len(p), nil
}

func (t *stderrTail) Lines() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	lines := append([]string(nil), t.lines...)
	if t.partial != "" {
		lines = append(lines, t.partial)
	}
	if n := len(lines) - stderrLinesKept; n > 0 {
		lines = lines[n:]
	}
	return lines
}

// crashAware turns errors from a plugin that has exited into ExitedError.
type crashAware struct {
	provider.UnimplementedProviderServer
	inner  provider.ProviderServer
	client *goplugin.Client
	path   string
	stderr *stderrTail
}

// check returns err, or an ExitedError when the plugin process is gone.
func (c crashAware) check(rpc string, err error) error {
	if err == nil || c.client == nil {
		return err
	}
	if status.Code(err) != codes.Unavailable && status.Code(err) != codes.Canceled {
		return err
	}
	// The process may not have been reaped yet when the call fails.
	for range 50 {
		if c.client.Exited() {
			return &ExitedError{Path: c.path, RPC: rpc, Stderr: c.stderr.Lines(), Err: err}
		}
		time.Sleep(20 * time.Millisecond)
	}
	return err
}

func (c crashAware) GetSchema(ctx context.Context, req *provider.GetSchemaRequest) (*provider.GetSchemaResponse, error) {
	resp, err := c.inner.GetSchema(ctx, req)
	return resp, c.check("GetSchema", err)
}

func (c crashAware) Configure(ctx context.Context, req *provider.ConfigureRequest) (*provider.ConfigureResponse, error) {
	resp, err := c.inner.Configure(ctx, req)
	return resp, c.check("Configure", err)
}

func (c crashAware) Plan(ctx context.Context, req *provider.PlanRequest) (*provider.PlanResponse, error) {
	resp, err := c.inner.Plan(ctx, req)
	return resp, c.check("Plan", err)
}

func (c crashAware) Apply(ctx context.Context, req *provider.ApplyRequest) (*provider.ApplyResponse, error) {
	resp, err := c.inner.Apply(ctx, req)
	return resp, c.check("Apply", err)
}

func (c crashAware) Read(ctx context.Context, req *provider.ReadRequest) (*provider.ReadResponse, error) {
	resp, err := c.inner.Read(ctx, req)
	return resp, c.check("Read", err)
}

func (c crashAware) Delete(ctx context.Context, req *provider.DeleteRequest) (*provider.DeleteResponse, error) {
	resp, err := c.inner.Delete(ctx, req)
	return resp, c.check("Delete", err)
}

func (c crashAware) ReadData(ctx context.Context, req *provider.ReadDataRequest) (*provider.ReadDataResponse, error) {
	resp, err := c.inner.ReadData(ctx, req)
	return resp, c.check("ReadData", err)
}
