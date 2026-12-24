package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/picklr-io/picklr/internal/engine"
	"github.com/picklr-io/picklr/internal/eval"
	"github.com/picklr-io/picklr/internal/ir"
	"github.com/picklr-io/picklr/internal/provider"
	"github.com/spf13/cobra"
)

var (
	destroyParallelism int
	destroyAutoApprove bool
	destroyJSON        bool
	destroyOnError     string
)

var destroyCmd = &cobra.Command{
	Use:   "destroy",
	Short: "Destroy all managed infrastructure",
	Long: `Destroys all resources managed by Picklr.

This command is the inverse of 'picklr apply'. It will delete all resources
tracked in the state file.`,
	RunE: runDestroy,
}

func init() {
	destroyCmd.Flags().BoolVar(&destroyAutoApprove, "auto-approve", false, "Skip interactive approval before destroying")
	destroyCmd.Flags().BoolVar(&destroyJSON, "json", false, "Output in JSON format")
	destroyCmd.Flags().BoolVar(&destroyJSONEvents, "json-events", false, "Stream progress as JSON lines, one object per event")
	destroyCmd.Flags().IntVar(&destroyParallelism, "parallelism", 10, "Run at most this many resource operations at once")
	destroyCmd.Flags().StringVar(&destroyOnError, "on-error", "fail", "Error handling mode: 'fail' (stop on first error) or 'continue' (apply remaining resources)")
}

var destroyJSONEvents bool

func runDestroy(cmd *cobra.Command, args []string) error {
	stopEvents, err := startJSONEvents(destroyJSONEvents, &destroyJSON)
	if err != nil {
		return err
	}
	defer stopEvents()
	wd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("failed to get working directory: %w", err)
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
		}
	}

	if err := requireApprovalFlag("destroy", destroyJSON, destroyAutoApprove); err != nil {
		return err
	}

	ctx := cmd.Context()

	// 1. Initialize components
	evaluator := eval.NewEvaluator(wd)
	stateMgr, err := openState(cmd.Context(), wd, evaluator, nil)
	if err != nil {
		return err
	}
	registry := provider.NewRegistry()
	eng := engine.NewEngine(registry)
	eng.ContinueOnError = destroyOnError == "continue"
	if destroyParallelism < 1 {
		return fmt.Errorf("--parallelism must be at least 1")
	}
	eng.Parallelism = destroyParallelism

	// 2. Lock state
	unlock, err := lockState(cmd.Context(), stateMgr)
	if err != nil {
		return err
	}
	defer unlock()

	// 3. Read state
	if !destroyJSON {
		fmt.Print("Reading state... ")
	}
	currentState, err := stateMgr.Read(ctx)
	if err != nil {
		if !destroyJSON {
			fmt.Println("FAILED")
		}
		return fmt.Errorf("failed to read state: %w", err)
	}
	if !destroyJSON {
		fmt.Println("OK")
	}

	if len(currentState.Resources) == 0 {
		if destroyJSON {
			return renderApplyResultJSON(&ir.Plan{Summary: &ir.PlanSummary{}}, currentState, cliOutput())
		}
		fmt.Println("No resources to destroy. State is empty.")
		return nil
	}

	// Load providers for all resources in state
	if err := loadStateProviders(registry, currentState); err != nil {
		return err
	}
	if err := registry.Configure(ctx, currentState.Providers); err != nil {
		return err
	}

	// 4. Generate destroy plan (empty config = delete everything)
	emptyCfg := &ir.Config{
		Resources: []*ir.Resource{},
		Outputs:   map[string]any{},
	}

	if !destroyJSON {
		fmt.Print("Calculating destroy plan... ")
	}
	if len(targets) > 0 {
		keepUntargeted(emptyCfg, currentState)
	}
	plan, err := eng.CreatePlanWithTargets(ctx, emptyCfg, currentState, targets)
	if err == nil && len(targets) > 0 {
		plan.Data = keptData(currentState)
	}
	if err != nil {
		if !destroyJSON {
			fmt.Println("FAILED")
		}
		return fmt.Errorf("destroy plan failed: %w", err)
	}
	if !destroyJSON {
		fmt.Println("OK")
	}

	if len(plan.Changes) == 0 {
		if destroyJSON {
			return renderApplyResultJSON(&ir.Plan{Summary: &ir.PlanSummary{}}, currentState, cliOutput())
		}
		fmt.Println("No resources to destroy.")
		return nil
	}

	// 5. Show what will be destroyed
	if !destroyJSON {
		fmt.Printf("\nPicklr will destroy the following %d resource(s):\n", len(plan.Changes))
		renderPlanChanges(plan)
		renderPlanSummary(plan)
	}

	// 6. Confirm
	if !destroyAutoApprove {
		if err := confirm("\nDo you really want to destroy all resources? (y/n): ", "destroy cancelled"); err != nil {
			return err
		}
	}

	// 7. Execute
	if !destroyJSON {
		fmt.Printf("\nDestroying %d resources...\n", len(plan.Changes))
	}

	if jsonEvents != nil {
		jsonEvents.start("destroy", plan)
	}
	var changes changeLog
	callback := func(event engine.ApplyEvent) {
		if jsonEvents != nil {
			jsonEvents.resource(event)
		}
		changes.record(event)
		if destroyJSON {
			return
		}
		switch event.Status {
		case "started":
			fmt.Printf("%s%s: Destroying...%s\n", colorize("\033[31m"), event.Address, colorize("\033[0m"))
		case "completed":
			fmt.Printf("%s%s: Destruction complete after %s%s\n", colorize("\033[31m"), event.Address, event.Duration.Round(time.Millisecond), colorize("\033[0m"))
		case "failed":
			fmt.Printf("%s%s: FAILED (%v)%s\n", colorize("\033[31m"), event.Address, event.Error, colorize("\033[0m"))
		}
	}

	saveAsYouGo(ctx, eng, stateMgr, currentState.Serial+1)
	doneChanging := makingChanges()
	newState, err := eng.ApplyPlanWithCallback(ctx, plan, currentState, auditCallback(plan, callback))
	doneChanging()
	if err != nil {
		// The resources that were changed are in currentState: a new serial
		// marks plans saved before this run stale, so they can't redo them.
		currentState.Serial++
		// Write even when an interrupt cancelled ctx.
		if werr := stateMgr.Write(context.WithoutCancel(ctx), currentState); werr != nil {
			fmt.Fprintf(os.Stderr, "Warning: failed to write the partial state: %v\n", werr)
		}
		if errors.Is(err, engine.ErrInterrupted) {
			err = fmt.Errorf("destroy %w: the changes made so far are saved in state; run destroy again to finish", engine.ErrInterrupted)
		} else {
			err = fmt.Errorf("destroy failed: %w", err)
		}
		if jsonEvents != nil {
			jsonEvents.result(plan, currentState, err)
		} else if destroyJSON {
			renderFailedResultJSON(plan, currentState, &changes, err, cliOutput())
		}
		return err
	}

	// 8. Write state
	if err := stateMgr.Write(context.WithoutCancel(ctx), newState); err != nil { // even after an interrupt
		return fmt.Errorf("failed to write state: %w", err)
	}

	if destroyJSON {
		return renderApplyResultJSON(plan, newState, cliOutput())
	}

	fmt.Printf("\nDestroy complete! %d resources destroyed.\n", plan.Summary.Delete)
	return nil
}
