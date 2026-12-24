package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/picklr-io/picklr/internal/engine"
	"github.com/picklr-io/picklr/internal/eval"
	"github.com/picklr-io/picklr/internal/ir"
	"github.com/picklr-io/picklr/internal/provider"
	"github.com/picklr-io/picklr/internal/state"
	"github.com/spf13/cobra"
)

var (
	planOutFile  string
	planJSON     bool
	planMarkdown bool
	planRefresh  bool
	planDetailed bool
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
	planCmd.Flags().BoolVar(&planMarkdown, "markdown", false, "Print the plan as Markdown, e.g. for a pull request comment")
	planCmd.Flags().BoolVar(&planRefresh, "refresh", false, "Refresh state before planning")
	planCmd.Flags().IntVar(&refreshParallelism, "parallelism", 10, "Read at most this many resources at once when refreshing (--refresh, --refresh-only)")
	planCmd.Flags().StringSliceVar(&replace, "replace", nil, "Plan a replacement of this resource even if its configuration is unchanged (can be specified multiple times)")
	planCmd.Flags().BoolVar(&planRefreshOnly, "refresh-only", false, "Show what changed outside Picklr and plan only recording it in state, with no resource changes")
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

var planDestroy, planRefreshOnly bool

// refreshOnlyPlan reads every resource and data source in st (a copy is
// refreshed) and returns a plan that records what was found, printing each
// result to w.
func refreshOnlyPlan(ctx context.Context, st *ir.State, registry *provider.Registry, w io.Writer) (*ir.Plan, error) {
	// Refreshing replaces a resource's inputs and outputs rather than
	// changing them, so copying each resource keeps st as it was.
	refreshed := *st
	refreshed.Resources = make([]*ir.ResourceState, len(st.Resources))
	for i, r := range st.Resources {
		c := *r
		refreshed.Resources[i] = &c
	}
	refreshed.Data = append([]*ir.ResourceState(nil), st.Data...)
	res := refreshAll(ctx, &refreshed, registry, w)
	if err := readFailure(res.failed); err != nil {
		return nil, err
	}
	serial := st.Serial
	return &ir.Plan{
		Metadata: &ir.PlanMetadata{
			Timestamp:    time.Now().UTC().Format(time.RFC3339),
			StateLineage: st.Lineage,
			StateSerial:  &serial,
		},
		Summary:        &ir.PlanSummary{},
		RefreshOnly:    true,
		RefreshedState: &refreshed,
		Drifted:        res.changed,
	}, nil
}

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
	if planJSON && planMarkdown {
		return fmt.Errorf("--json and --markdown can't be used together")
	}
	if refreshParallelism < 1 {
		return fmt.Errorf("--parallelism must be at least 1")
	}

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
	eng.RemoteState = remoteStateReader(wd, evaluator)
	eng.Replace = replace

	// 2. Load Config
	if !planQuiet() {
		fmt.Print("Loading configuration... ")
	}
	cfg, err := evaluator.LoadConfig(ctx, entryPoint, externalProps)
	if err != nil {
		if !planQuiet() {
			fmt.Println("FAILED")
		}
		return fmt.Errorf("failed to load config: %w", err)
	}
	if !planQuiet() {
		fmt.Println("OK")
	}
	if planRefreshOnly && (planDestroy || len(replace) > 0) {
		return fmt.Errorf("--refresh-only can't be used with --destroy or --replace")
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

	if planRefreshOnly {
		if err := registry.Configure(ctx, engine.ProviderSettings(cfg, currentState)); err != nil {
			return err
		}
		var w io.Writer = os.Stdout
		if planQuiet() {
			w = io.Discard
		} else {
			fmt.Println("\nReading every resource for changes made outside Picklr...")
		}
		if err := checkRefreshTargets(currentState); err != nil {
			return err
		}
		plan, err := refreshOnlyPlan(ctx, currentState, registry, w)
		if err != nil {
			return err
		}
		if planJSON {
			if err := renderPlanJSON(plan, cliOutput()); err != nil {
				return err
			}
		} else if planMarkdown {
			if err := renderPlanMarkdown(plan, cliOutput()); err != nil {
				return err
			}
		} else if plan.HasChanges() {
			fmt.Printf("\nApplying this plan records the %d change(s) above in state; it changes no resources.\n", len(plan.Drifted))
		} else {
			fmt.Println("\nNo changes. State matches the infrastructure.")
		}
		if err := savePlan(plan, !planQuiet()); err != nil {
			return err
		}
		return planExit(plan)
	}

	// 3.5 Auto-refresh if requested
	if planRefresh && len(currentState.Resources) > 0 {
		// Read with the same provider settings the plan will use.
		if err := registry.Configure(ctx, engine.ProviderSettings(cfg, currentState)); err != nil {
			return err
		}
		if !planQuiet() {
			fmt.Print("Refreshing state... ")
		}
		drifted, err := refreshStateInPlace(ctx, currentState, registry)
		if err != nil {
			if !planQuiet() {
				fmt.Println("FAILED")
			}
			return err
		}
		if !planQuiet() {
			fmt.Println("OK")
			renderDriftChanges(drifted)
		}
	}

	// 4. Create Plan
	if !planQuiet() {
		fmt.Print("Calculating plan... ")
	}
	targetedDestroy := planDestroy && len(targets) > 0
	if targetedDestroy {
		keepUntargeted(cfg, currentState)
	}
	plan, err := eng.CreatePlanWithTargets(ctx, cfg, currentState, targets)
	if err == nil && targetedDestroy {
		plan.Data = keptData(currentState)
	}
	if err != nil {
		if !planQuiet() {
			fmt.Println("FAILED")
		}
		return fmt.Errorf("plan generation failed: %w", err)
	}
	if !planQuiet() {
		fmt.Println("OK")
	}

	// 5. Output
	if planQuiet() {
		render := renderPlanJSON
		if planMarkdown {
			render = renderPlanMarkdown
		}
		if err := render(plan, cliOutput()); err != nil {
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
	renderCheckResults(plan.CheckResults)

	if err := savePlan(plan, true); err != nil {
		return err
	}

	return planExit(plan)
}

// planQuiet says plan prints only the plan (as JSON or Markdown), without
// progress messages.
func planQuiet() bool { return planJSON || planMarkdown }

// savePlan writes the plan to the --out file, if one was given.
func savePlan(plan *ir.Plan, announce bool) error {
	if planOutFile == "" {
		return nil
	}
	data, err := encodePlanFile(plan)
	if err != nil {
		return err
	}
	if err := state.WritePrivateFile(planOutFile, data); err != nil {
		return fmt.Errorf("failed to write plan to %s: %w", planOutFile, err)
	}
	if announce {
		fmt.Printf("\nPlan saved to %s\n", planOutFile)
	}
	return nil
}

// keepUntargeted makes a targeted destroy leave the rest of state alone:
// cfg (a destroyConfig) keeps the outputs state records.
func keepUntargeted(cfg *ir.Config, st *ir.State) {
	cfg.Outputs = make(map[string]any, len(st.Outputs))
	for k, v := range st.Outputs {
		cfg.Outputs[k] = jsonFriendly(v)
	}
	cfg.SensitiveOutputs = st.SensitiveOutputs
}

// keptData is what the data sources in st read, for a targeted destroy's
// plan to carry over, since apply records only the reads a plan holds.
func keptData(st *ir.State) []*ir.DataRead {
	var reads []*ir.DataRead
	for _, d := range st.Data {
		reads = append(reads, &ir.DataRead{
			Address:  d.Address(),
			Resource: &ir.Resource{Type: d.Type, Name: d.Name, Provider: d.Provider, Properties: friendlyMap(d.Inputs)},
			Outputs:  friendlyMap(d.Outputs),
		})
	}
	return reads
}
