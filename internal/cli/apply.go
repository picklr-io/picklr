package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/picklr-io/picklr/internal/engine"
	"github.com/picklr-io/picklr/internal/eval"
	"github.com/picklr-io/picklr/internal/ir"
	"github.com/picklr-io/picklr/internal/provider"
	"github.com/picklr-io/picklr/internal/state"
	"github.com/spf13/cobra"
)

var (
	applyParallelism int
	applyAutoApprove bool
	applyJSON        bool
	applyRefresh     bool
	applyOnError     string
)

var applyCmd = &cobra.Command{
	Use:   "apply [path|plan-file]",
	Short: "Apply a configuration",
	Long: `Build or change infrastructure according to Picklr configuration files.

If a saved plan file (JSON) is provided, it will be applied directly
without recalculating the plan.`,
	RunE: runApply,
}

func init() {
	applyCmd.Flags().BoolVar(&applyAutoApprove, "auto-approve", false, "Skip interactive approval of plan before applying")
	applyCmd.Flags().BoolVar(&applyJSON, "json", false, "Output in JSON format")
	applyCmd.Flags().BoolVar(&applyJSONEvents, "json-events", false, "Stream progress as JSON lines, one object per event")
	applyCmd.Flags().BoolVar(&applyRefreshOnly, "refresh-only", false, "Record changes made outside Picklr in state, changing no resources")
	applyCmd.Flags().BoolVar(&applyRefresh, "refresh", false, "Refresh state before applying")
	applyCmd.Flags().StringSliceVar(&replace, "replace", nil, "Replace this resource even if its configuration is unchanged (can be specified multiple times)")
	applyCmd.Flags().IntVar(&applyParallelism, "parallelism", 10, "Run at most this many resource operations at once")
	applyCmd.Flags().StringVar(&applyOnError, "on-error", "fail", "Error handling mode: 'fail' (stop on first error) or 'continue' (apply remaining resources)")
}

var applyJSONEvents bool

func runApply(cmd *cobra.Command, args []string) error {
	stopEvents, err := startJSONEvents(applyJSONEvents, &applyJSON)
	if err != nil {
		return err
	}
	defer stopEvents()
	wd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("failed to get working directory: %w", err)
	}
	entryPoint := "main.pkl"

	// Check if argument is a saved plan file
	var savedPlan *ir.Plan
	if len(args) > 0 {
		if data, err := os.ReadFile(args[0]); err == nil {
			if data, err = decodePlanFile(args[0], data); err != nil {
				return err
			}
			var plan ir.Plan
			if json.Unmarshal(data, &plan) == nil && plan.Summary != nil {
				savedPlan = &plan
			}
		}
	}

	if savedPlan == nil && len(args) > 0 {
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
	eng.ContinueOnError = applyOnError == "continue"
	if applyParallelism < 1 {
		return fmt.Errorf("--parallelism must be at least 1")
	}
	eng.Parallelism = applyParallelism
	refreshParallelism = applyParallelism
	eng.Replace = replace
	// A saved plan was approved when it was made; anything else needs a
	// prompt, which JSON output can't carry.
	if savedPlan == nil {
		if err := requireApprovalFlag("apply", applyJSON, applyAutoApprove); err != nil {
			return err
		}
	}
	if savedPlan != nil && len(replace) > 0 {
		return fmt.Errorf("--replace can't be used with a saved plan: pass it to plan instead")
	}

	// 2. Load the configuration (it names the state backend)
	var cfg *ir.Config
	if savedPlan == nil {
		if !applyJSON {
			fmt.Print("Loading configuration... ")
		}
		cfg, err = evaluator.LoadConfig(ctx, entryPoint, externalProps)
		if err != nil {
			if !applyJSON {
				fmt.Println("FAILED")
			}
			return fmt.Errorf("failed to load config: %w", err)
		}
		if !applyJSON {
			fmt.Println("OK")
		}
	}

	// 3. Lock and read state
	stateMgr, err := openState(ctx, wd, evaluator, cfg)
	if err != nil {
		return err
	}
	unlock, err := lockState(cmd.Context(), stateMgr)
	if err != nil {
		return err
	}
	defer unlock()

	currentState, err := stateMgr.Read(ctx)
	if err != nil {
		return fmt.Errorf("failed to read state: %w", err)
	}

	var plan *ir.Plan

	if savedPlan != nil {
		// Apply saved plan
		if !applyJSON {
			fmt.Println("Using saved plan file...")
		}
		plan = savedPlan
		if err := engine.CheckPlanFresh(plan, currentState); err != nil {
			return err
		}
		if plan.RefreshOnly {
			return recordRefresh(ctx, stateMgr, plan, currentState)
		}

		// Load providers referenced by the plan changes
		providersSeen := make(map[string]bool)
		for _, change := range plan.Changes {
			provName := ""
			if change.Desired != nil {
				provName = change.Desired.Provider
			} else if change.Prior != nil {
				provName = change.Prior.Provider
			}
			if provName != "" && !providersSeen[provName] {
				providersSeen[provName] = true
				if err := registry.LoadProvider(provName); err != nil {
					return fmt.Errorf("failed to load provider %s: %w", provName, err)
				}
			}
		}
	} else {
		// Auto-load providers
		if err := loadRequiredProviders(registry, cfg); err != nil {
			return err
		}
		if err := loadStateProviders(registry, currentState); err != nil {
			return err
		}

		if applyRefreshOnly {
			if len(replace) > 0 {
				return fmt.Errorf("--refresh-only can't be used with --replace")
			}
			if err := checkRefreshTargets(currentState); err != nil {
				return err
			}
			if err := registry.Configure(ctx, engine.ProviderSettings(cfg, currentState)); err != nil {
				return err
			}
			var w io.Writer = os.Stdout
			if applyJSON {
				w = io.Discard
			} else {
				fmt.Println("\nReading every resource for changes made outside Picklr...")
			}
			plan, err := refreshOnlyPlan(ctx, currentState, registry, w)
			if err != nil {
				return err
			}
			if !plan.HasChanges() {
				if !applyJSON {
					fmt.Println("\nNo changes. State matches the infrastructure.")
				}
				return nil
			}
			if !applyAutoApprove {
				q := fmt.Sprintf("\nRecord these %d change(s) in state? No resources will change. (y/n): ", len(plan.Drifted))
				if err := confirm(q, "apply cancelled"); err != nil {
					return err
				}
			}
			return recordRefresh(ctx, stateMgr, plan, currentState)
		}

		// Auto-refresh if requested
		if applyRefresh && len(currentState.Resources) > 0 {
			// Read with the same provider settings the plan will use.
			if err := registry.Configure(ctx, engine.ProviderSettings(cfg, currentState)); err != nil {
				return err
			}
			if !applyJSON {
				fmt.Print("Refreshing state... ")
			}
			drifted, err := refreshStateInPlace(ctx, currentState, registry)
			if err != nil {
				if !applyJSON {
					fmt.Println("FAILED")
				}
				return err
			}
			if !applyJSON {
				fmt.Println("OK")
				renderDriftChanges(drifted)
			}
		}

		if !applyJSON {
			fmt.Print("Calculating plan... ")
		}
		plan, err = eng.CreatePlanWithTargets(ctx, cfg, currentState, targets)
		if err != nil {
			if !applyJSON {
				fmt.Println("FAILED")
			}
			return fmt.Errorf("plan generation failed: %w", err)
		}
		if !applyJSON {
			fmt.Println("OK")
		}
	}

	if !plan.HasChanges() {
		// What data sources read is recorded even when nothing else
		// changes, so state shows the latest reads.
		if reads := changedDataReads(plan, currentState); len(reads) > 0 {
			currentState.Data = nil
			for _, d := range plan.Data {
				currentState.Data = append(currentState.Data, engine.DataState(d))
			}
			currentState.Serial++
			if err := stateMgr.Write(ctx, currentState); err != nil {
				return fmt.Errorf("failed to write state: %w", err)
			}
			if !applyJSON {
				fmt.Printf("Recorded what %d data source(s) read: %s\n", len(reads), strings.Join(reads, ", "))
			}
		}
		if applyJSON {
			return renderApplyResultJSON(plan, currentState, cliOutput())
		}
		fmt.Println("No changes. Infrastructure is up-to-date.")
		renderCheckResults(engine.EvaluateChecks(plan.Checks, currentState, nil))
		return nil
	}

	if !applyJSON {
		fmt.Println("\nPicklr will perform the following actions:")
		renderPlanChanges(plan)
		renderPlanSummary(plan)
	}

	// A saved plan was reviewed when it was made: it runs without asking.
	if !applyAutoApprove && savedPlan == nil {
		if err := confirm("\nDo you want to perform these actions? (y/n): ", "apply cancelled"); err != nil {
			return err
		}
	}

	// 5. Apply Plan with progress events
	if !applyJSON {
		fmt.Printf("\nApplying %d changes...\n", len(plan.Changes))
	}
	if jsonEvents != nil {
		jsonEvents.start("apply", plan)
	}

	var changes changeLog
	callback := func(event engine.ApplyEvent) {
		if jsonEvents != nil {
			jsonEvents.resource(event)
		}
		changes.record(event)
		if applyJSON {
			return // Suppress progress in JSON mode
		}
		switch event.Status {
		case "started":
			actionVerb := "Creating"
			color := colorize("\033[32m")
			switch event.Action {
			case "UPDATE":
				actionVerb = "Modifying"
				color = colorize("\033[33m")
			case "REPLACE":
				actionVerb = "Replacing"
				color = colorize("\033[33m")
			case "DELETE":
				actionVerb = "Destroying"
				color = colorize("\033[31m")
			}
			fmt.Printf("%s%s: %s...%s\n", color, event.Address, actionVerb, colorize("\033[0m"))
		case "completed":
			actionVerb := "Creation complete"
			color := colorize("\033[32m")
			switch event.Action {
			case "UPDATE":
				actionVerb = "Modification complete"
				color = colorize("\033[33m")
			case "REPLACE":
				actionVerb = "Replacement complete"
				color = colorize("\033[33m")
			case "DELETE":
				actionVerb = "Destruction complete"
				color = colorize("\033[31m")
			case "IMPORT":
				actionVerb = "Import complete"
			}
			fmt.Printf("%s%s: %s after %s%s\n", color, event.Address, actionVerb, event.Duration.Round(time.Millisecond), colorize("\033[0m"))
		case "failed":
			fmt.Printf("%s%s: FAILED (%v)%s\n", colorize("\033[31m"), event.Address, event.Error, colorize("\033[0m"))
		}
	}

	saveAsYouGo(ctx, eng, stateMgr, currentState.Serial+1)
	doneChanging := makingChanges()
	newState, err := eng.ApplyPlanWithCallback(ctx, plan, currentState, auditCallback(plan, callback))
	doneChanging()
	if err != nil {
		// Write partial state on failure so successful changes aren't lost
		// The resources that were changed are in currentState: a new serial
		// marks plans saved before this run stale, so they can't redo them.
		currentState.Serial++
		// Write even when an interrupt cancelled ctx.
		if werr := stateMgr.Write(context.WithoutCancel(ctx), currentState); werr != nil {
			fmt.Fprintf(os.Stderr, "Warning: failed to write the partial state: %v\n", werr)
		}
		if errors.Is(err, engine.ErrInterrupted) {
			err = fmt.Errorf("apply %w: the changes made so far are saved in state; run apply again to finish", engine.ErrInterrupted)
		} else {
			err = fmt.Errorf("apply failed: %w", err)
		}
		if jsonEvents != nil {
			jsonEvents.result(plan, currentState, err)
		} else if applyJSON {
			renderFailedResultJSON(plan, currentState, &changes, err, cliOutput())
		}
		return err
	}

	// 6. Persist state
	if err := stateMgr.Write(context.WithoutCancel(ctx), newState); err != nil { // even after an interrupt
		return fmt.Errorf("failed to write state: %w", err)
	}

	if applyJSON {
		return renderApplyResultJSON(plan, newState, cliOutput())
	}

	fmt.Println("\nApply complete! Resources: " +
		fmt.Sprintf("%d added, %d changed, %d destroyed.",
			plan.Summary.Create+plan.Summary.Replace, plan.Summary.Update, plan.Summary.Delete+plan.Summary.Replace))
	if plan.Summary.Read > 0 {
		fmt.Printf("Data sources read: %d.\n", plan.Summary.Read)
	}

	if len(newState.Outputs) > 0 {
		fmt.Println("\nOutputs:")
		outputs := maskValues(newState.Outputs, newState.SensitiveOutputs)
		for _, k := range sortedKeys(outputs) {
			fmt.Printf("  %s = %s\n", k, formatValue(outputs[k]))
		}
	}
	renderCheckResults(engine.EvaluateChecks(plan.Checks, newState, nil))

	return nil
}

var applyRefreshOnly bool

// recordRefresh writes the state a refresh-only plan found.
func recordRefresh(ctx context.Context, stateMgr state.Backend, plan *ir.Plan, current *ir.State) error {
	if plan.RefreshedState == nil {
		return fmt.Errorf("refresh-only plan has no refreshed state")
	}
	if !plan.HasChanges() {
		if !applyJSON {
			fmt.Println("No changes. State matches the infrastructure.")
		}
		return nil
	}
	next := *plan.RefreshedState
	next.Serial = current.Serial + 1
	if err := stateMgr.Write(ctx, &next); err != nil {
		return fmt.Errorf("failed to write state: %w", err)
	}
	if !applyJSON {
		fmt.Printf("\nRefresh recorded: %d change(s) written to state.\n", len(plan.Drifted))
	}
	return nil
}

// changedDataReads names the data sources whose read in plan differs from
// what st records, and those st records that plan no longer reads.
func changedDataReads(plan *ir.Plan, st *ir.State) []string {
	recorded := make(map[string]*ir.ResourceState, len(st.Data))
	for _, d := range st.Data {
		recorded[d.Address()] = d
	}
	var changed []string
	for _, d := range plan.Data {
		prior, ok := recorded[d.Address]
		delete(recorded, d.Address)
		if !ok || len(outputChanges(prior.Outputs, d.Outputs)) > 0 {
			changed = append(changed, d.Address)
		}
	}
	for addr := range recorded {
		changed = append(changed, addr)
	}
	sort.Strings(changed)
	return changed
}
