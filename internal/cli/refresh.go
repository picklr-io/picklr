package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"

	"github.com/picklr-io/picklr/internal/engine"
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

	if len(currentState.Resources) == 0 && len(currentState.Data) == 0 {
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

	// Data sources are read again with the settings state recorded.
	reread := 0
	if len(currentState.Data) > 0 {
		eng := engine.NewEngine(registry)
		fmt.Printf("\nReading %d data source(s)...\n\n", len(currentState.Data))
		for i, d := range currentState.Data {
			addr := d.Address()
			read, err := eng.RereadData(ctx, d)
			if err != nil {
				fmt.Printf("  %s: ERROR (%v)\n", addr, err)
				continue
			}
			changes := outputChanges(d.Outputs, read.Outputs)
			if len(changes) == 0 {
				fmt.Printf("  %s: OK\n", addr)
				continue
			}
			fmt.Printf("  %s%s: CHANGED (state updated; the next plan uses the new values)%s\n", colorize("\033[33m"), addr, colorize("\033[0m"))
			for _, k := range changes {
				fmt.Printf("      %s: %s -> %s\n", k, formatValue(d.Outputs[k]), formatValue(read.Outputs[k]))
			}
			currentState.Data[i] = read
			reread++
		}
	}

	// Write updated state
	if drifted > 0 || deleted > 0 || reread > 0 {
		currentState.Serial++
		if err := stateMgr.Write(ctx, currentState); err != nil {
			return fmt.Errorf("failed to write state: %w", err)
		}
	}

	if len(currentState.Data) > 0 {
		fmt.Printf("\nRefresh complete. %d drifted, %d deleted, %d data source(s) changed.\n", drifted, deleted, reread)
	} else {
		fmt.Printf("\nRefresh complete. %d drifted, %d deleted.\n", drifted, deleted)
	}
	return nil
}

// outputChanges names the attributes whose values differ, sorted.
func outputChanges(before, after map[string]any) []string {
	var names []string
	for _, k := range sortedKeys(after) {
		b, ok := before[k]
		if !ok || !reflect.DeepEqual(normalizeJSON(b), normalizeJSON(after[k])) {
			names = append(names, k)
		}
	}
	for _, k := range sortedKeys(before) {
		if _, ok := after[k]; !ok {
			names = append(names, k)
		}
	}
	return names
}

// normalizeJSON round-trips v through JSON, so values decoded from state
// and from a provider compare equal.
func normalizeJSON(v any) any {
	data, err := json.Marshal(jsonFriendly(v))
	if err != nil {
		return v
	}
	var out any
	_ = json.Unmarshal(data, &out)
	return out
}
