package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/picklr-io/picklr/internal/engine"
	"github.com/picklr-io/picklr/internal/eval"
	"github.com/picklr-io/picklr/internal/provider"
	"github.com/spf13/cobra"
)

var (
	checkJSON    bool
	checkRefresh bool
)

var checkCmd = &cobra.Command{
	Use:   "check [path]",
	Short: "Test the configuration's checks against current state",
	Long: `Tests the checks in the configuration against the current state, without
planning or changing anything, for monitoring jobs.

With --refresh, every resource is read first (state isn't written), so the
checks see the infrastructure as it is now. The command exits 1 when any
check fails or can't be tested, e.g. because it refers to a resource that
isn't in state.`,
	Args: cobra.MaximumNArgs(1),
	RunE: runCheck,
}

func init() {
	checkCmd.Flags().BoolVar(&checkJSON, "json", false, "Print the results as a JSON array")
	checkCmd.Flags().BoolVar(&checkRefresh, "refresh", false, "Read every resource first, without writing state")
	checkCmd.Flags().IntVar(&refreshParallelism, "parallelism", 10, "With --refresh, read at most this many resources at once")
}

// configLocation splits an optional path argument into the directory and
// entry point, as plan does.
func configLocation(args []string) (wd, entryPoint string, err error) {
	wd, err = os.Getwd()
	if err != nil {
		return "", "", fmt.Errorf("failed to get working directory: %w", err)
	}
	entryPoint = "main.pkl"
	if len(args) == 0 {
		return wd, entryPoint, nil
	}
	absPath, err := filepath.Abs(args[0])
	if err != nil {
		return "", "", fmt.Errorf("failed to resolve path %s: %w", args[0], err)
	}
	info, err := os.Stat(absPath)
	if err != nil {
		return "", "", fmt.Errorf("failed to stat path %s: %w", args[0], err)
	}
	if info.IsDir() {
		return absPath, entryPoint, nil
	}
	return filepath.Dir(absPath), filepath.Base(absPath), nil
}

func runCheck(cmd *cobra.Command, args []string) error {
	if refreshParallelism < 1 {
		return fmt.Errorf("--parallelism must be at least 1")
	}
	wd, entryPoint, err := configLocation(args)
	if err != nil {
		return err
	}
	ctx := cmd.Context()
	evaluator := eval.NewEvaluator(wd)
	cfg, err := evaluator.LoadConfig(ctx, entryPoint, externalProps)
	if err != nil {
		return fmt.Errorf("failed to load config: %w", err)
	}
	if err := engine.ValidateConfig(cfg); err != nil {
		return err
	}
	if len(cfg.Checks) == 0 {
		if checkJSON {
			fmt.Fprintln(cliOutput(), "[]")
			return nil
		}
		fmt.Println("The configuration has no checks.")
		return nil
	}

	stateMgr, err := openState(ctx, wd, evaluator, cfg)
	if err != nil {
		return err
	}
	st, err := stateMgr.Read(ctx)
	if err != nil {
		return fmt.Errorf("failed to read state: %w", err)
	}
	if checkRefresh && len(st.Resources) > 0 {
		registry := provider.NewRegistry()
		if err := loadStateProviders(registry, st); err != nil {
			return err
		}
		if err := registry.Configure(ctx, engine.ProviderSettings(cfg, st)); err != nil {
			return err
		}
		if !checkJSON {
			fmt.Print("Reading resources... ")
		}
		if _, err := refreshStateInPlace(ctx, st, registry); err != nil {
			if !checkJSON {
				fmt.Println("FAILED")
			}
			return err
		}
		if !checkJSON {
			fmt.Println("OK")
		}
	}

	results := engine.EvaluateChecks(cfg.Checks, st, nil)
	if checkJSON {
		data, err := json.MarshalIndent(results, "", "  ")
		if err != nil {
			return err
		}
		fmt.Fprintln(cliOutput(), string(data))
	} else {
		renderCheckResults(results)
	}
	if _, failed, unknown := countChecks(results); failed+unknown > 0 {
		return fmt.Errorf("%d of %d check(s) failed or couldn't be tested", failed+unknown, len(results))
	}
	return nil
}
