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

var (
	planOutFile  string
	planJSON     bool
	planRefresh  bool
	planDetailed bool
	planProps    map[string]string
)

var planCmd = &cobra.Command{
	Use:   "plan",
	Short: "Generate an execution plan",
	Long: `Generates an execution plan showing what actions Picklr will take
to reach the desired state defined in your configuration.

The plan shows:
  - Resources to be created
  - Resources to be updated (with diff)
  - Resources to be deleted`,
	RunE: runPlan,
}

func init() {
	planCmd.Flags().StringVarP(&planOutFile, "out", "o", "", "Write plan to file")
	planCmd.Flags().BoolVar(&planJSON, "json", false, "Output in JSON format")
	planCmd.Flags().BoolVar(&planRefresh, "refresh", false, "Refresh state before planning")
	planCmd.Flags().StringToStringVarP(&planProps, "prop", "D", nil, "Set external properties (format: key=value)")
	planCmd.Flags().StringSliceVar(&replace, "replace", nil, "Plan a replacement of this resource even if its configuration is unchanged (can be specified multiple times)")
	planCmd.Flags().BoolVar(&planDestroy, "destroy", false, "Plan destroying every resource in state (or the --target resources and their dependents)")
	planCmd.Flags().BoolVar(&planDetailed, "detailed-exitcode", false, "Exit 0 when there are no changes, 1 on an error, 2 when there are changes")
}

// planExit is the outcome of a plan with --detailed-exitcode: an exit
// status 2 when the plan has changes.
func planExit(plan *ir.Plan) error {
	if planDetailed && plan.HasChanges() {
		return &ExitCodeError{Code: 2}
	}
	return nil
}

var planDestroy bool

// destroyConfig is the configuration a destroy plans against: no resources,
// data sources or outputs, with cfg's provider and backend settings.
func destroyConfig(cfg *ir.Config) *ir.Config {
	return &ir.Config{
		Resources:    []*ir.Resource{},
		Outputs:      map[string]any{},
		Providers:    cfg.Providers,
		StateBackend: cfg.StateBackend,
	}
}

func runPlan(cmd *cobra.Command, args []string) error {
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
	ctx := cmd.Context()

	// 1. Initialize Components
	evaluator := eval.NewEvaluator(wd)
	registry := provider.NewRegistry()
	eng := engine.NewEngine(registry)
	eng.Replace = replace

	// 2. Load Config
	if !planJSON {
		fmt.Print("Loading configuration... ")
	}
	cfg, err := evaluator.LoadConfig(ctx, entryPoint, planProps)
	if err != nil {
		if !planJSON {
			fmt.Println("FAILED")
		}
		return fmt.Errorf("failed to load config: %w", err)
	}
	if !planJSON {
		fmt.Println("OK")
	}
	if planDestroy {
		if len(replace) > 0 {
			return fmt.Errorf("--replace can't be used with --destroy")
		}
		cfg = destroyConfig(cfg)
	}

	// Auto-load providers required by the config
	if err := loadRequiredProviders(registry, cfg); err != nil {
		return err
	}

	// 3. Load State
	stateMgr, err := openState(ctx, wd, evaluator, cfg)
	if err != nil {
		return err
	}
	currentState, err := stateMgr.Read(ctx)
	if err != nil {
		return fmt.Errorf("failed to read state: %w", err)
	}

	// Also load providers for resources in state (needed for DELETE planning)
	if err := loadStateProviders(registry, currentState); err != nil {
		return err
	}

	// 3.5 Auto-refresh if requested
	if planRefresh && len(currentState.Resources) > 0 {
		// Read with the same provider settings the plan will use.
		if err := registry.Configure(ctx, engine.ProviderSettings(cfg, currentState)); err != nil {
			return err
		}
		if !planJSON {
			fmt.Print("Refreshing state... ")
		}
		drifted := refreshStateInPlace(ctx, currentState, registry)
		if !planJSON {
			fmt.Println("OK")
			renderDriftChanges(drifted)
		}
	}

	// 4. Create Plan
	if !planJSON {
		fmt.Print("Calculating plan... ")
	}
	plan, err := eng.CreatePlanWithTargets(ctx, cfg, currentState, targets)
	if err != nil {
		if !planJSON {
			fmt.Println("FAILED")
		}
		return fmt.Errorf("plan generation failed: %w", err)
	}
	if !planJSON {
		fmt.Println("OK")
	}

	// 5. Output
	if planJSON {
		if err := renderPlanJSON(plan, cliOutput()); err != nil {
			return err
		}
		if err := savePlan(plan, false); err != nil {
			return err
		}
		return planExit(plan)
	}

	if plan.HasChanges() {
		fmt.Println("\nPicklr will perform the following actions:")
		renderPlanChanges(plan)
	} else {
		fmt.Println("\nNo changes. Infrastructure is up-to-date.")
	}

	renderPlanSummary(plan)

	if err := savePlan(plan, true); err != nil {
		return err
	}

	return planExit(plan)
}

// savePlan writes the plan to the --out file, if one was given.
func savePlan(plan *ir.Plan, announce bool) error {
	if planOutFile == "" {
		return nil
	}
	data, err := json.MarshalIndent(plan, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal plan: %w", err)
	}
	if err := os.WriteFile(planOutFile, data, 0644); err != nil {
		return fmt.Errorf("failed to write plan to %s: %w", planOutFile, err)
	}
	if announce {
		fmt.Printf("\nPlan saved to %s\n", planOutFile)
	}
	return nil
}
