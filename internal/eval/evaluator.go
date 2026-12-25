package eval

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/apple/pkl-go/pkl"
	"github.com/picklr-io/picklr/internal/ir"
	"github.com/picklr-io/picklr/internal/logging"
	"github.com/picklr-io/picklr/pkg/schemas"
)

// Evaluator handles PKL evaluation into IR types.
type Evaluator struct {
	projectDir string
}

func NewEvaluator(projectDir string) *Evaluator {
	return &Evaluator{
		projectDir: projectDir,
	}
}

// baseOptions returns the evaluator options shared by config and state evaluation:
// the embedded "picklr:" schemas (and plugins' schemas under
// picklr:/plugins/), and a logger that only surfaces PKL warnings
// (such as unmapped properties) in debug mode.
func baseOptions() []func(*pkl.EvaluatorOptions) {
	return []func(*pkl.EvaluatorOptions){
		pkl.PreconfiguredOptions,
		pkl.WithFs(schemaFS{}, schemas.Scheme),
		func(o *pkl.EvaluatorOptions) {
			if logging.IsDebug() {
				o.Logger = pkl.StderrLogger
			} else {
				o.Logger = pkl.NoopLogger
			}
		},
	}
}

// LoadConfig evaluates the main configuration file and returns the IR.
func (e *Evaluator) LoadConfig(ctx context.Context, entryPoint string, properties map[string]string) (*ir.Config, error) {
	// Ensure entryPoint is absolute or relative to projectDir
	if !filepath.IsAbs(entryPoint) {
		entryPoint = filepath.Join(e.projectDir, entryPoint)
	}

	evaluator, err := newConfigEvaluator(ctx, entryPoint, properties)
	if err != nil {
		return nil, err
	}
	defer evaluator.Close()

	var cfg ir.Config
	if err := evaluator.EvaluateModule(ctx, pkl.FileSource(entryPoint), &cfg); err != nil {
		return nil, fmt.Errorf("failed to evaluate config: %w", err)
	}

	if cfg.RequiredVersion != nil {
		if err := CheckRequiredVersion(*cfg.RequiredVersion, PicklrVersion); err != nil {
			return nil, err
		}
	}

	cfg.Outputs = normalizeMap(cfg.Outputs)
	cfg.Providers = normalizeMap(cfg.Providers)
	for _, res := range cfg.Resources {
		res.Properties = normalizeMap(res.Properties)
		res.ForEach = normalizeMap(res.ForEach)
		res.Provider = ir.ProviderName(res.Provider, res.ProviderAlias)
	}
	for _, d := range cfg.Data {
		d.Properties = normalizeMap(d.Properties)
		d.ForEach = normalizeMap(d.ForEach)
		d.Provider = ir.ProviderName(d.Provider, d.ProviderAlias)
	}

	return &cfg, nil
}

// newConfigEvaluator makes an evaluator for the configuration at
// entryPoint (absolute), with the given external properties.
func newConfigEvaluator(ctx context.Context, entryPoint string, properties map[string]string) (pkl.Evaluator, error) {
	opts := baseOptions()
	if len(properties) > 0 {
		opts = append(opts, func(o *pkl.EvaluatorOptions) {
			if o.Properties == nil {
				o.Properties = make(map[string]string)
			}
			for k, v := range properties {
				o.Properties[k] = v
			}
		})
	}

	var (
		evaluator pkl.Evaluator
		err       error
	)
	// Use a project evaluator only when the config's directory declares a PklProject;
	// plain configurations (such as the one `picklr init` writes) don't need one.
	configDir := filepath.Dir(entryPoint)
	if _, statErr := os.Stat(filepath.Join(configDir, "PklProject")); statErr == nil {
		u, perr := url.Parse("file://" + filepath.ToSlash(configDir) + "/")
		if perr != nil {
			return nil, fmt.Errorf("failed to parse project directory URL: %w", perr)
		}
		evaluator, err = pkl.NewProjectEvaluator(ctx, u, opts...)
	} else {
		evaluator, err = pkl.NewEvaluator(ctx, opts...)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to create PKL evaluator: %w", err)
	}
	return evaluator, nil
}

// LoadTest evaluates a `picklr test` file.
func (e *Evaluator) LoadTest(ctx context.Context, path string) (*ir.TestFile, error) {
	if !filepath.IsAbs(path) {
		path = filepath.Join(e.projectDir, path)
	}
	evaluator, err := newConfigEvaluator(ctx, path, nil)
	if err != nil {
		return nil, err
	}
	defer evaluator.Close()

	var tf ir.TestFile
	if err := evaluator.EvaluateModule(ctx, pkl.FileSource(path), &tf); err != nil {
		return nil, fmt.Errorf("failed to evaluate test file: %w", err)
	}
	for _, r := range tf.Runs {
		if r.Expect != nil {
			r.Expect.Outputs = normalizeMap(r.Expect.Outputs)
			for addr, attrs := range r.Expect.Attributes {
				r.Expect.Attributes[addr] = normalizeMap(attrs)
			}
		}
	}
	return &tf, nil
}

// LoadRequiredProviders evaluates only the configuration's
// requiredProviders, so it works before the plugins whose schemas the rest
// of the configuration imports are installed.
func (e *Evaluator) LoadRequiredProviders(ctx context.Context, entryPoint string, properties map[string]string) (map[string]*ir.RequiredProvider, error) {
	if !filepath.IsAbs(entryPoint) {
		entryPoint = filepath.Join(e.projectDir, entryPoint)
	}
	evaluator, err := newConfigEvaluator(ctx, entryPoint, properties)
	if err != nil {
		return nil, err
	}
	defer evaluator.Close()
	var required map[string]*ir.RequiredProvider
	err = evaluator.EvaluateExpression(ctx, pkl.FileSource(entryPoint), "requiredProviders ?? new Mapping {}", &required)
	if err != nil {
		// A configuration amending a Config.pkl from before requiredProviders.
		if strings.Contains(err.Error(), "Cannot find property `requiredProviders`") {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to evaluate requiredProviders: %w", err)
	}
	return required, nil
}

// LoadState evaluates a state file and returns the IR.
func (e *Evaluator) LoadState(ctx context.Context, stateFile string) (*ir.State, error) {
	return e.loadState(ctx, pkl.FileSource(stateFile))
}

// LoadStateText loads state from its Pkl text, which must amend the state
// schema by an absolute URI (picklr:/State.pkl). Decrypted state is loaded
// this way so the plaintext never reaches the disk.
func (e *Evaluator) LoadStateText(ctx context.Context, text string) (*ir.State, error) {
	return e.loadState(ctx, pkl.TextSource(text))
}

func (e *Evaluator) loadState(ctx context.Context, source *pkl.ModuleSource) (*ir.State, error) {
	evaluator, err := pkl.NewEvaluator(ctx, baseOptions()...)
	if err != nil {
		return nil, fmt.Errorf("failed to create PKL evaluator: %w", err)
	}
	defer evaluator.Close()

	var state ir.State
	if err := evaluator.EvaluateModule(ctx, source, &state); err != nil {
		return nil, fmt.Errorf("failed to evaluate state: %w", err)
	}

	// PKL mappings decode as map[any]any, which encoding/json can't marshal.
	// Normalize once here so every consumer sees JSON-friendly values.
	state.Outputs = normalizeMap(state.Outputs)
	state.Providers = normalizeMap(state.Providers)
	for _, res := range state.Resources {
		res.Inputs = normalizeMap(res.Inputs)
		res.Outputs = normalizeMap(res.Outputs)
	}

	return &state, nil
}

func normalizeMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = normalizeValue(v)
	}
	return out
}

// normalizeValue recursively converts map[any]any into map[string]any.
func normalizeValue(v any) any {
	switch val := v.(type) {
	case map[any]any:
		out := make(map[string]any, len(val))
		for k, item := range val {
			out[fmt.Sprintf("%v", k)] = normalizeValue(item)
		}
		return out
	case map[string]any:
		return normalizeMap(val)
	case []any:
		out := make([]any, len(val))
		for i, item := range val {
			out[i] = normalizeValue(item)
		}
		return out
	default:
		return val
	}
}
