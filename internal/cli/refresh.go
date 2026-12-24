package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"reflect"
	"strings"

	"github.com/picklr-io/picklr/internal/engine"
	"github.com/picklr-io/picklr/internal/eval"
	"github.com/picklr-io/picklr/internal/ir"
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

func init() {
	refreshCmd.Flags().IntVar(&refreshParallelism, "parallelism", 10, "Read at most this many resources at once")
}

func runRefresh(cmd *cobra.Command, args []string) error {
	wd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("failed to get working directory: %w", err)
	}

	if refreshParallelism < 1 {
		return fmt.Errorf("--parallelism must be at least 1")
	}
	ctx := cmd.Context()
	evaluator := eval.NewEvaluator(wd)
	stateMgr, err := openState(cmd.Context(), wd, evaluator, nil)
	if err != nil {
		return err
	}
	registry := provider.NewRegistry()

	// Lock state
	unlock, err := lockState(stateMgr)
	if err != nil {
		return err
	}
	defer unlock()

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

	if err := checkRefreshTargets(currentState); err != nil {
		return err
	}
	res := refreshAll(ctx, currentState, registry, os.Stdout)
	drifted, deleted, reread := res.drifted, res.deleted, res.reread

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
	// What could be read is recorded; the rest still fails the command.
	return readFailure(res.failed)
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

// refreshResult counts what refreshAll found.
type refreshResult struct {
	drifted, deleted, reread int
	// changed lists the addresses that drifted, were deleted or read
	// something new.
	changed []string
	// failed lists the resources and data sources that couldn't be read.
	failed []string
}

// readFailure is the error a refresh returns when some resources or data
// sources couldn't be read, after recording what could.
func readFailure(failed []string) error {
	if len(failed) == 0 {
		return nil
	}
	return fmt.Errorf("%d resource(s) or data source(s) could not be read: %s", len(failed), strings.Join(failed, ", "))
}

// refreshAll reads every resource and data source in st from its provider,
// updating st in place and printing what each one found.
func refreshAll(ctx context.Context, st *ir.State, registry *provider.Registry, w io.Writer) refreshResult {
	selected := refreshSelection(st)
	count := 0
	for _, res := range st.Resources {
		if selected(res) {
			count++
		}
	}
	reads := readResources(ctx, st, registry)
	if count < len(st.Resources) {
		fmt.Fprintf(w, "Refreshing %d of %d resource(s) (--target)...\n\n", count, len(st.Resources))
	} else {
		fmt.Fprintf(w, "Refreshing %d resource(s)...\n\n", len(st.Resources))
	}

	var r refreshResult

	kept := st.Resources[:0]
	for _, rd := range reads {
		res := rd.res
		if !rd.selected {
			kept = append(kept, res)
			continue
		}
		addr := res.Address()
		if rd.noProvider != nil {
			fmt.Fprintf(w, "  %s: ERROR (provider %s not available)\n", addr, res.Provider)
			r.failed = append(r.failed, addr)
			kept = append(kept, res)
			continue
		}
		d, err := rd.drift, rd.err
		if err != nil {
			fmt.Fprintf(w, "  %s: ERROR (%v)\n", addr, err)
			r.failed = append(r.failed, addr)
			kept = append(kept, res)
			continue
		}

		switch {
		case d.Deleted:
			fmt.Fprintf(w, "  %s%s: DELETED (no longer exists; removed from state, so the next plan recreates it)%s\n", colorize("\033[31m"), addr, colorize("\033[0m"))
			r.deleted++
			r.changed = append(r.changed, addr)
			continue
		case len(d.Attributes) > 0:
			fmt.Fprintf(w, "  %s%s: DRIFTED (the next plan restores the configuration)%s\n", colorize("\033[33m"), addr, colorize("\033[0m"))
			for _, a := range d.Attributes {
				fmt.Fprintf(w, "      %s: %s -> %s\n", a.Name, formatValue(a.Recorded), formatValue(a.Live))
			}
			r.drifted++
			r.changed = append(r.changed, addr)
		case d.Outputs:
			fmt.Fprintf(w, "  %s%s: DRIFTED (state updated)%s\n", colorize("\033[33m"), addr, colorize("\033[0m"))
			r.drifted++
			r.changed = append(r.changed, addr)
		default:
			fmt.Fprintf(w, "  %s: OK\n", addr)
		}
		kept = append(kept, res)
	}

	st.Resources = kept

	// Data sources are read again with the settings state recorded.
	if len(st.Data) > 0 {
		eng := engine.NewEngine(registry)
		fmt.Fprintf(w, "\nReading %d data source(s)...\n\n", len(st.Data))
		for i, d := range st.Data {
			addr := d.Address()
			read, err := eng.RereadData(ctx, d)
			if err != nil {
				fmt.Fprintf(w, "  %s: ERROR (%v)\n", addr, err)
				r.failed = append(r.failed, addr)
				continue
			}
			changes := outputChanges(d.Outputs, read.Outputs)
			if len(changes) == 0 {
				fmt.Fprintf(w, "  %s: OK\n", addr)
				continue
			}
			fmt.Fprintf(w, "  %s%s: CHANGED (state updated; the next plan uses the new values)%s\n", colorize("\033[33m"), addr, colorize("\033[0m"))
			for _, k := range changes {
				fmt.Fprintf(w, "      %s: %s -> %s\n", k, formatValue(d.Outputs[k]), formatValue(read.Outputs[k]))
			}
			st.Data[i] = read
			r.reread++
			r.changed = append(r.changed, addr)
		}
	}

	return r
}

// refreshSelection says which resources in st a refresh reads: all of them
// without --target, otherwise those a target selects (ir.MatchAddress) and
// what they depend on, as state records it.
func refreshSelection(st *ir.State) func(*ir.ResourceState) bool {
	if len(targets) == 0 {
		return func(*ir.ResourceState) bool { return true }
	}
	byAddr := make(map[string]*ir.ResourceState, len(st.Resources))
	for _, r := range st.Resources {
		byAddr[r.Address()] = r
	}
	chosen := map[string]bool{}
	var visit func(addr string)
	visit = func(addr string) {
		if chosen[addr] {
			return
		}
		chosen[addr] = true
		if r, ok := byAddr[addr]; ok {
			for _, dep := range r.Dependencies {
				visit(dep)
			}
		}
	}
	for _, r := range st.Resources {
		for _, t := range targets {
			if ir.MatchAddress(t, r.Type, r.Name) {
				visit(r.Address())
			}
		}
	}
	return func(r *ir.ResourceState) bool { return chosen[r.Address()] }
}

// checkRefreshTargets fails when a --target selects nothing in state, for
// commands that only refresh (a plan's targets may name new resources).
func checkRefreshTargets(st *ir.State) error {
	for _, t := range targets {
		found := false
		for _, r := range st.Resources {
			if ir.MatchAddress(t, r.Type, r.Name) {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("target %q matches no resource in state", t)
		}
	}
	return nil
}
