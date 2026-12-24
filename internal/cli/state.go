package cli

import (
	"context"
	"fmt"
	"os"
	"sort"

	"github.com/picklr-io/picklr/internal/engine"
	"github.com/picklr-io/picklr/internal/eval"
	"github.com/picklr-io/picklr/internal/ir"
	"github.com/picklr-io/picklr/internal/state"
	"github.com/spf13/cobra"
)

var stateCmd = &cobra.Command{
	Use:   "state",
	Short: "Manage Picklr state",
	Long:  `Commands for inspecting and modifying Picklr state.`,
}

var stateListCmd = &cobra.Command{
	Use:   "list [address...]",
	Short: "List resources in state",
	Long: `Lists the resources and data sources in state. Given addresses, lists
only those selected by one of them: an exact address, a resource type
(aws:S3.Bucket), or a glob pattern (null_resource.web-*, aws:EC2.*).
--id lists the resource whose id output is the given value.`,
	RunE: runStateList,
}

// stateListID selects resources by their id output (state list --id).
var stateListID string

var stateShowCmd = &cobra.Command{
	Use:   "show <address>...",
	Short: "Show attributes of resources",
	Long: `Shows the recorded attributes of resources and data sources.

Each argument is an address, a resource type or a glob pattern, and must
match something in state. A single exact address prints one resource (an
object with --json); otherwise every match is printed (an array with --json).`,
	Args: cobra.MinimumNArgs(1),
	RunE: runStateShow,
}

var stateMvCmd = &cobra.Command{
	Use:   "mv <source> <destination>",
	Short: "Move a resource to a new address",
	Args:  cobra.ExactArgs(2),
	RunE:  runStateMv,
}

var stateRmCmd = &cobra.Command{
	Use:   "rm <address>...",
	Short: "Remove resources from state (does not destroy)",
	Long: `Forgets resources (they are not destroyed) or data source reads. Each
argument is an exact address, a resource type or a glob pattern, and must
match something in state, or nothing is removed.`,
	Args: cobra.MinimumNArgs(1),
	RunE: runStateRm,
}

func init() {
	stateCmd.AddCommand(stateListCmd)
	stateCmd.AddCommand(stateShowCmd)
	stateCmd.AddCommand(stateMvCmd)
	stateCmd.AddCommand(stateRmCmd)
	stateListCmd.Flags().BoolVar(&stateJSON, "json", false, "Output in JSON format")
	stateMvCmd.Flags().BoolVar(&stateDryRun, "dry-run", false, "Print what would change without writing state")
	stateRmCmd.Flags().BoolVar(&stateDryRun, "dry-run", false, "Print what would change without writing state")
	stateListCmd.Flags().StringVar(&stateListID, "id", "", "List only the resource whose id output is this value")
	stateShowCmd.Flags().BoolVar(&stateJSON, "json", false, "Output in JSON format")
}

// stateJSON selects JSON output for state list and show.
var stateJSON bool

// stateResourceJSON is a resource as state list and show --json print it.
type stateResourceJSON struct {
	Address      string         `json:"address"`
	Type         string         `json:"type"`
	Name         string         `json:"name"`
	Provider     string         `json:"provider"`
	Inputs       map[string]any `json:"inputs,omitempty"`
	Outputs      map[string]any `json:"outputs,omitempty"`
	Dependencies []string       `json:"dependencies,omitempty"`
	Sensitive    []string       `json:"sensitive,omitempty"`
	// Mode is "data" for a data source's read, empty for a resource.
	Mode string `json:"mode,omitempty"`
}

// stringKeyed converts Pkl-decoded nested maps so they marshal as JSON.
func stringKeyed(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	return jsonFriendly(m).(map[string]any)
}

// printJSON writes v as indented JSON.
func printJSON(v any) error {
	data, err := marshalVersioned(v)
	if err != nil {
		return fmt.Errorf("failed to marshal JSON: %w", err)
	}
	fmt.Fprintln(cliOutput(), string(data))
	return nil
}

func loadStateMgr(ctx context.Context) (state.Backend, error) {
	wd, err := os.Getwd()
	if err != nil {
		return nil, fmt.Errorf("failed to get working directory: %w", err)
	}
	return openState(ctx, wd, eval.NewEvaluator(wd), nil)
}

func runStateList(cmd *cobra.Command, args []string) error {
	mgr, err := loadStateMgr(cmd.Context())
	if err != nil {
		return err
	}

	s, err := mgr.Read(cmd.Context())
	if err != nil {
		return fmt.Errorf("failed to read state: %w", err)
	}

	selected := func(r *ir.ResourceState) bool {
		if stateListID != "" && fmt.Sprint(r.Outputs["id"]) != stateListID {
			return false
		}
		if len(args) == 0 {
			return true
		}
		for _, p := range args {
			if ir.MatchAddress(p, r.Type, r.Name) {
				return true
			}
		}
		return false
	}
	var resources, data []*ir.ResourceState
	for _, r := range s.Resources {
		if selected(r) {
			resources = append(resources, r)
		}
	}
	for _, d := range s.Data {
		if selected(d) {
			data = append(data, d)
		}
	}
	filtered := len(args) > 0 || stateListID != ""

	if stateJSON {
		list := make([]stateResourceJSON, 0, len(resources)+len(data))
		for _, res := range resources {
			list = append(list, stateResourceJSON{Address: res.Address(), Type: res.Type, Name: res.Name, Provider: res.Provider})
		}
		for _, d := range data {
			list = append(list, stateResourceJSON{Address: d.Address(), Type: d.Type, Name: d.Name, Provider: d.Provider, Mode: "data"})
		}
		return printJSON(list)
	}

	if len(resources) == 0 && len(data) == 0 {
		if filtered && (len(s.Resources) > 0 || len(s.Data) > 0) {
			fmt.Println("No resources in state match.")
		} else {
			fmt.Println("No resources in state.")
		}
		return nil
	}

	fmt.Printf("State version: %d, serial: %d, lineage: %s\n\n", s.Version, s.Serial, s.Lineage)
	for _, res := range resources {
		fmt.Printf("  %s (provider: %s)\n", res.Address(), res.Provider)
	}
	for _, d := range data {
		fmt.Printf("  %s (data source, provider: %s)\n", d.Address(), d.Provider)
	}
	if len(data) > 0 {
		fmt.Printf("\nTotal: %d resource(s), %d data source(s)\n", len(resources), len(data))
	} else {
		fmt.Printf("\nTotal: %d resource(s)\n", len(resources))
	}

	return nil
}

// findInState returns the resource, or else the data source read, at addr.
func findInState(s *ir.State, addr string) (res *ir.ResourceState, isData bool) {
	for _, r := range s.Resources {
		if r.Address() == addr {
			return r, false
		}
	}
	for _, d := range s.Data {
		if d.Address() == addr {
			return d, true
		}
	}
	return nil, false
}

func runStateShow(cmd *cobra.Command, args []string) error {
	mgr, err := loadStateMgr(cmd.Context())
	if err != nil {
		return err
	}

	s, err := mgr.Read(cmd.Context())
	if err != nil {
		return fmt.Errorf("failed to read state: %w", err)
	}

	// A single exact address prints one object; anything else (several
	// arguments, a type or a pattern) prints every match, as an array with
	// --json.
	if len(args) == 1 {
		if res, isData := findInState(s, args[0]); res != nil {
			if stateJSON {
				return printJSON(stateShowJSON(res, isData))
			}
			printStateResource(res, isData)
			return nil
		}
	}

	type match struct {
		res    *ir.ResourceState
		isData bool
	}
	var matches []match
	seen := make(map[*ir.ResourceState]bool)
	for _, p := range args {
		matched := false
		for _, r := range s.Resources {
			if ir.MatchAddress(p, r.Type, r.Name) {
				matched = true
				if !seen[r] {
					seen[r] = true
					matches = append(matches, match{r, false})
				}
			}
		}
		for _, d := range s.Data {
			if ir.MatchAddress(p, d.Type, d.Name) {
				matched = true
				if !seen[d] {
					seen[d] = true
					matches = append(matches, match{d, true})
				}
			}
		}
		if !matched {
			return fmt.Errorf("resource %s not found in state", p)
		}
	}

	// Resources first, then data sources, each by address.
	sort.SliceStable(matches, func(i, j int) bool {
		if matches[i].isData != matches[j].isData {
			return !matches[i].isData
		}
		return matches[i].res.Address() < matches[j].res.Address()
	})

	if stateJSON {
		out := make([]stateResourceJSON, 0, len(matches))
		for _, m := range matches {
			out = append(out, stateShowJSON(m.res, m.isData))
		}
		return printJSON(out)
	}
	for i, m := range matches {
		if i > 0 {
			fmt.Println()
		}
		printStateResource(m.res, m.isData)
	}
	return nil
}

// stateShowJSON is one resource or data source as state show --json prints
// it, with sensitive values masked.
func stateShowJSON(res *ir.ResourceState, isData bool) stateResourceJSON {
	m := maskedResourceState(res)
	out := stateResourceJSON{
		Address: m.Address(), Type: m.Type, Name: m.Name, Provider: m.Provider,
		Inputs:       stringKeyed(m.Inputs),
		Outputs:      stringKeyed(m.Outputs),
		Dependencies: m.Dependencies, Sensitive: m.Sensitive,
	}
	if isData {
		out.Mode = "data"
	}
	return out
}

// printStateResource prints one resource or data source as state show does.
func printStateResource(res *ir.ResourceState, isData bool) {
	if isData {
		fmt.Printf("# %s (data source)\n", res.Address())
	} else {
		fmt.Printf("# %s\n", res.Address())
	}
	fmt.Printf("  provider = %s\n", res.Provider)
	fmt.Printf("  type     = %s\n", res.Type)
	fmt.Printf("  name     = %s\n", res.Name)

	if len(res.Inputs) > 0 {
		fmt.Println("\n  Inputs:")
		inputs := maskValues(res.Inputs, res.Sensitive)
		for _, k := range sortedKeys(inputs) {
			fmt.Printf("    %s = %s\n", k, formatValue(inputs[k]))
		}
	}

	if len(res.Outputs) > 0 {
		fmt.Println("\n  Outputs:")
		outputs := maskValues(res.Outputs, res.Sensitive)
		for _, k := range sortedKeys(outputs) {
			fmt.Printf("    %s = %s\n", k, formatValue(outputs[k]))
		}
	}

	if res.InputsHash != "" && !isData {
		fmt.Printf("\n  inputs_hash = %s\n", res.InputsHash)
	}
}

// stateDryRun makes state mv and state rm print what they would change
// without writing state.
var stateDryRun bool

func runStateMv(cmd *cobra.Command, args []string) error {
	mgr, err := loadStateMgr(cmd.Context())
	if err != nil {
		return err
	}

	if !stateDryRun {
		unlock, err := lockState(cmd.Context(), mgr)
		if err != nil {
			return err
		}
		defer unlock()
	}

	s, err := mgr.Read(cmd.Context())
	if err != nil {
		return fmt.Errorf("failed to read state: %w", err)
	}

	src, dst := args[0], args[1]
	found, err := engine.MoveResource(s, src, dst)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("resource %s not found in state", src)
	}

	if stateDryRun {
		fmt.Printf("Would move %s to %s (dry run: state not changed)\n", src, dst)
		return nil
	}

	s.Serial++
	if err := mgr.Write(cmd.Context(), s); err != nil {
		return fmt.Errorf("failed to write state: %w", err)
	}

	fmt.Printf("Moved %s to %s\n", src, dst)
	return nil
}

func runStateRm(cmd *cobra.Command, args []string) error {
	mgr, err := loadStateMgr(cmd.Context())
	if err != nil {
		return err
	}

	if !stateDryRun {
		unlock, err := lockState(cmd.Context(), mgr)
		if err != nil {
			return err
		}
		defer unlock()
	}

	s, err := mgr.Read(cmd.Context())
	if err != nil {
		return fmt.Errorf("failed to read state: %w", err)
	}

	// Every address or pattern must select something before anything is
	// removed: all or nothing.
	selected := func(res *ir.ResourceState) bool {
		for _, p := range args {
			if ir.MatchAddress(p, res.Type, res.Name) {
				return true
			}
		}
		return false
	}
	for _, p := range args {
		matched := false
		for _, res := range append(append([]*ir.ResourceState(nil), s.Resources...), s.Data...) {
			if ir.MatchAddress(p, res.Type, res.Name) {
				matched = true
				break
			}
		}
		if !matched {
			return fmt.Errorf("resource or data source %s not found in state", p)
		}
	}

	var removed, removedData []string
	drop := func(list []*ir.ResourceState, names *[]string) []*ir.ResourceState {
		kept := make([]*ir.ResourceState, 0, len(list))
		for _, res := range list {
			if selected(res) {
				*names = append(*names, res.Address())
				continue
			}
			kept = append(kept, res)
		}
		return kept
	}
	s.Resources = drop(s.Resources, &removed)
	s.Data = drop(s.Data, &removedData)

	verb := "Removed"
	if stateDryRun {
		verb = "Would remove"
	} else {
		s.Serial++
		if err := mgr.Write(cmd.Context(), s); err != nil {
			return fmt.Errorf("failed to write state: %w", err)
		}
	}
	for _, addr := range removed {
		fmt.Printf("%s %s from state (resource was NOT destroyed)\n", verb, addr)
	}
	for _, addr := range removedData {
		fmt.Printf("%s data source %s from state (the next plan reads it again)\n", verb, addr)
	}
	if stateDryRun {
		fmt.Println("Dry run: state not changed.")
	}
	return nil
}
