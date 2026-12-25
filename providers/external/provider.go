// Package external is the compiled-in external provider: the external_data
// data source, a program run while planning that prints a JSON object.
package external

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
	"github.com/picklr-io/picklr/providers/internal/decode"
)

// Provider implements the external provider.
type Provider struct {
	pb.UnimplementedProviderServer
}

// New returns an external provider.
func New() *Provider { return &Provider{} }

func (p *Provider) GetSchema(ctx context.Context, req *pb.GetSchemaRequest) (*pb.GetSchemaResponse, error) {
	return &pb.GetSchemaResponse{}, nil
}

func (p *Provider) Configure(ctx context.Context, req *pb.ConfigureRequest) (*pb.ConfigureResponse, error) {
	return &pb.ConfigureResponse{}, nil
}

// ProgramConfig is an external_data source's configuration.
type ProgramConfig struct {
	Program        []string          `json:"program"`
	Query          map[string]string `json:"query"`
	WorkingDir     string            `json:"workingDir"`
	TimeoutSeconds int               `json:"timeoutSeconds"`
	// ResultFormat is "flat" (the default: an object of strings, recorded
	// as `result`) or "json" (any JSON value, recorded as `result_json`).
	ResultFormat string `json:"resultFormat"`
}

// maxExcerpt caps how much output an error message quotes.
const maxExcerpt = 2000

// programError is a failed run: permanent, so it isn't retried because its
// output mentions something that looks transient.
type programError struct{ msg string }

func (e *programError) Error() string   { return e.msg }
func (e *programError) Permanent() bool { return true }

// ReadData runs an external_data source's program.
func (p *Provider) ReadData(ctx context.Context, req *pb.ReadDataRequest) (*pb.ReadDataResponse, error) {
	if req.Type != "external_data" {
		return nil, fmt.Errorf("unknown data source type %s", req.Type)
	}
	var cfg ProgramConfig
	if err := json.Unmarshal(req.ConfigJson, &cfg); err != nil {
		return nil, fmt.Errorf("failed to parse config: %w", err)
	}
	stdout, err := cfg.run(ctx)
	if err != nil {
		return nil, err
	}
	command := strings.Join(cfg.Program, " ")
	var out map[string]any
	switch cfg.ResultFormat {
	case "", "flat":
		result, err := flatResult(command, stdout)
		if err != nil {
			return nil, err
		}
		out = map[string]any{"result": result}
	case "json":
		v, err := decode.Decode("json", stdout)
		if err != nil {
			return nil, &programError{fmt.Sprintf("external_data: %s must print JSON (%v)%s", command, err, quote(string(stdout)))}
		}
		out = map[string]any{"result_json": v}
	default:
		return nil, fmt.Errorf("external_data: unknown resultFormat %q (want flat or json)", cfg.ResultFormat)
	}
	b, err := json.Marshal(out)
	if err != nil {
		return nil, err
	}
	return &pb.ReadDataResponse{StateJson: b}, nil
}

// run runs the program and returns its standard output.
func (cfg ProgramConfig) run(ctx context.Context) ([]byte, error) {
	if len(cfg.Program) == 0 || cfg.Program[0] == "" {
		return nil, fmt.Errorf("external_data: program is empty")
	}
	timeout := time.Duration(cfg.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	// exec resolves a relative program path from cmd.Dir.
	name := cfg.Program[0]
	query := cfg.Query
	if query == nil {
		query = map[string]string{}
	}
	stdin, err := json.Marshal(query)
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, name, cfg.Program[1:]...)
	cmd.Dir = cfg.WorkingDir
	cmd.Stdin = bytes.NewReader(stdin)
	cmd.WaitDelay = 5 * time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	command := strings.Join(cfg.Program, " ")
	if err := cmd.Run(); err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, &programError{fmt.Sprintf("external_data: %s timed out after %s", command, timeout)}
		}
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return nil, &programError{fmt.Sprintf("external_data: %s exited with status %d%s", command, exit.ExitCode(), quote(stderr.String()))}
		}
		return nil, &programError{fmt.Sprintf("external_data: running %s: %v", command, err)}
	}
	return stdout.Bytes(), nil
}

// flatResult parses output that must be a JSON object of strings.
func flatResult(command string, stdout []byte) (map[string]string, error) {
	var raw map[string]any
	if err := json.Unmarshal(stdout, &raw); err != nil || raw == nil {
		return nil, &programError{fmt.Sprintf("external_data: %s must print a JSON object of strings%s", command, quote(string(stdout)))}
	}
	result := make(map[string]string, len(raw))
	for k, v := range raw {
		s, ok := v.(string)
		if !ok {
			return nil, &programError{fmt.Sprintf("external_data: %s printed %q as %s; every value must be a string", command, k, kind(v))}
		}
		result[k] = s
	}
	return result, nil
}

func kind(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case bool:
		return "a boolean"
	case float64:
		return "a number"
	case []any:
		return "an array"
	case map[string]any:
		return "an object"
	}
	return fmt.Sprintf("%T", v)
}

// quote is output for an error message, cut to its end when long.
func quote(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if len(s) > maxExcerpt {
		s = "..." + s[len(s)-maxExcerpt:]
	}
	return ":\n" + s
}

// Plan and Apply are never called: the provider has no resources.
func (p *Provider) Plan(ctx context.Context, req *pb.PlanRequest) (*pb.PlanResponse, error) {
	return nil, fmt.Errorf("the external provider has no resource type %s", req.Type)
}

func (p *Provider) Apply(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	return nil, fmt.Errorf("the external provider has no resource type %s", req.Type)
}
