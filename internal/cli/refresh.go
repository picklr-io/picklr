package cli

import (
	"fmt"
	"os"

	"github.com/picklr-io/picklr/internal/eval"
	"github.com/picklr-io/picklr/internal/provider"
	"github.com/spf13/cobra"
)

var refreshCmd = &cobra.Command{
	Use:   "refresh",
	Short: "Update state to match real infrastructure",
	Long: `Reads the current state of all managed resources from their providers
and updates the state file to reflect actual infrastructure.

This detects drift between what Picklr thinks exists and what actually exists.`,
	RunE: runRefresh,
}

func runRefresh(cmd *cobra.Command, args []string) error {
	wd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("failed to get working directory: %w", err)
	}

	ctx := cmd.Context()
	evaluator := eval.NewEvaluator(wd)
	stateMgr, err := openState(cmd.Context(), wd, evaluator, nil)
	if err != nil {
		return err
	}
	registry := provider.NewRegistry()

	// Lock state
	if err := lockState(stateMgr); err != nil {
		return err
	}
	defer stateMgr.Unlock()

	// Read state
	fmt.Print("Reading state... ")
	currentState, err := stateMgr.Read(ctx)
	if err != nil {
		fmt.Println("FAILED")
		return fmt.Errorf("failed to read state: %w", err)
	}
	fmt.Println("OK")

	if len(currentState.Resources) == 0 {
		fmt.Println("No resources to refresh.")
		return nil
	}

	// Load providers
	if err := loadStateProviders(registry, currentState); err != nil {
		return err
	}
	if err := registry.Configure(ctx, currentState.Providers); err != nil {
		return err
	}

	fmt.Printf("Refreshing %d resource(s)...\n\n", len(currentState.Resources))

	drifted := 0
	deleted := 0

	kept := currentState.Resources[:0]
	for _, res := range currentState.Resources {
		addr := fmt.Sprintf("%s.%s", res.Type, res.Name)
		prov, err := registry.Get(res.Provider)
		if err != nil {
			fmt.Printf("  %s: SKIP (provider %s not available)\n", addr, res.Provider)
			kept = append(kept, res)
			continue
		}

		d, err := refreshResource(ctx, res, prov)
		if err != nil {
			fmt.Printf("  %s: ERROR (%v)\n", addr, err)
			kept = append(kept, res)
			continue
		}

		switch {
		case d.Deleted:
			fmt.Printf("  %s%s: DELETED (no longer exists; removed from state, so the next plan recreates it)%s\n", colorize("\033[31m"), addr, colorize("\033[0m"))
			deleted++
			continue
		case len(d.Attributes) > 0:
			fmt.Printf("  %s%s: DRIFTED (the next plan restores the configuration)%s\n", colorize("\033[33m"), addr, colorize("\033[0m"))
			for _, a := range d.Attributes {
				fmt.Printf("      %s: %s -> %s\n", a.Name, formatValue(a.Recorded), formatValue(a.Live))
			}
			drifted++
		case d.Outputs:
			fmt.Printf("  %s%s: DRIFTED (state updated)%s\n", colorize("\033[33m"), addr, colorize("\033[0m"))
			drifted++
		default:
			fmt.Printf("  %s: OK\n", addr)
		}
		kept = append(kept, res)
	}

	currentState.Resources = kept

	// Write updated state
	if drifted > 0 || deleted > 0 {
		currentState.Serial++
		if err := stateMgr.Write(ctx, currentState); err != nil {
			return fmt.Errorf("failed to write state: %w", err)
		}
	}

	fmt.Printf("\nRefresh complete. %d drifted, %d deleted.\n", drifted, deleted)
	return nil
}
