package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/picklr-io/picklr/internal/engine"
	"github.com/picklr-io/picklr/internal/eval"
	"github.com/picklr-io/picklr/internal/ir"
	"github.com/picklr-io/picklr/internal/provider"
	"github.com/spf13/cobra"
)

var validateJSON bool

func init() {
	validateCmd.Flags().BoolVar(&validateJSON, "json", false, "Print the result as JSON (exit status 1 when invalid)")
}

// validateResult is validate's JSON output.
type validateResult struct {
	Valid       bool   `json:"valid"`
	Resources   int    `json:"resources"`
	DataSources int    `json:"data_sources"`
	Outputs     int    `json:"outputs"`
	Error       string `json:"error,omitempty"`
}

// checkConfig loads entryPoint and checks it as a plan would before
// planning: the Pkl evaluates, providers exist, and addresses and
// dependencies are sound.
func checkConfig(evaluator *eval.Evaluator, cmd *cobra.Command, entryPoint string) (*ir.Config, error) {
	cfg, err := evaluator.LoadConfig(cmd.Context(), entryPoint, externalProps)
	if err != nil {
		return nil, err
	}
	if err := loadRequiredProviders(provider.NewRegistry(), cfg); err != nil {
		return cfg, err
	}
	return cfg, engine.ValidateConfig(cfg)
}

var validateCmd = &cobra.Command{
	Use:   "validate [path]",
	Short: "Validate PKL configuration files",
	Long: `Validates the syntax and types of the configuration, that its providers
exist, and that resource addresses are unique and dependencies resolve
without a cycle.`,
	RunE: runValidate,
}

func runValidate(cmd *cobra.Command, args []string) error {
	if !validateJSON {
		fmt.Println("Validating configuration...")
	}

	wd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("failed to get working directory: %w", err)
	}
	entryPoint := "main.pkl"

	if len(args) > 0 {
		absPath, err := filepath.Abs(args[0])
		if err != nil {
			return fmt.Errorf("failed to resolve path %s: %w", args[0], err)
		}

		info, err := os.Stat(absPath)
		if err != nil {
			return fmt.Errorf("failed to stat path %s: %w", args[0], err)
		}

		if info.IsDir() {
			wd = absPath
		} else {
			wd = filepath.Dir(absPath)
			entryPoint = filepath.Base(absPath)
		}
	}

	evaluator := eval.NewEvaluator(wd)

	if validateJSON {
		cfg, err := checkConfig(evaluator, cmd, entryPoint)
		res := validateResult{Valid: err == nil}
		if cfg != nil {
			res.Resources = len(engine.ExpandForEach(cfg.Resources))
			res.DataSources = len(cfg.Data)
			res.Outputs = len(cfg.Outputs)
		}
		if err != nil {
			res.Error = err.Error()
		}
		data, _ := json.MarshalIndent(res, "", "  ")
		fmt.Fprintln(cliOutput(), string(data))
		if err != nil {
			return &ExitCodeError{Code: 1}
		}
		return nil
	}

	fmt.Printf("Checking %s... ", entryPoint)
	if _, err := checkConfig(evaluator, cmd, entryPoint); err != nil {
		fmt.Println("FAILED")
		return fmt.Errorf("validation failed: %w", err)
	}
	fmt.Println("OK")

	fmt.Println("\nConfiguration is valid!")
	return nil
}
