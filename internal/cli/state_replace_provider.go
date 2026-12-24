package cli

import (
	"fmt"
	"reflect"

	"github.com/picklr-io/picklr/internal/ir"
	"github.com/spf13/cobra"
)

var (
	replaceProviderAutoApprove bool
	replaceProviderDryRun      bool
	replaceProviderJSON        bool
)

var stateReplaceProviderCmd = &cobra.Command{
	Use:   "replace-provider <from> <to>",
	Short: "Change the provider resources in state are managed by",
	Long: `Records provider <to> instead of <from> for every resource and data
source in state, and moves the provider settings state keeps for <from>
(used by destroy, refresh and import) to <to>. Use it when a provider is
renamed, for example when a plugin takes over resources under another name.
Change the configuration to match.`,
	Args: cobra.ExactArgs(2),
	RunE: runStateReplaceProvider,
}

func init() {
	stateCmd.AddCommand(stateReplaceProviderCmd)
	f := stateReplaceProviderCmd.Flags()
	f.BoolVar(&replaceProviderAutoApprove, "auto-approve", false, "Skip interactive approval")
	f.BoolVar(&replaceProviderDryRun, "dry-run", false, "Print what would change without writing state")
	f.BoolVar(&replaceProviderJSON, "json", false, "Print the result as JSON")
}

// replaceProviderResult is what state replace-provider changed (or would).
type replaceProviderResult struct {
	From          string   `json:"from"`
	To            string   `json:"to"`
	Resources     []string `json:"resources"`
	Data          []string `json:"data"`
	SettingsMoved bool     `json:"settings_moved"`
	DryRun        bool     `json:"dry_run"`
	Serial        int      `json:"serial,omitempty"`
}

// usesProvider says whether a state entry is managed by provider name; an
// entry recording no provider is the null provider's.
func usesProvider(rs *ir.ResourceState, name string) bool {
	return rs.Provider == name || (rs.Provider == "" && name == "null")
}

// replaceProvider rewrites st in place, returning what it changed. It
// refuses when to already has different settings recorded.
func replaceProvider(st *ir.State, from, to string) (*replaceProviderResult, error) {
	res := &replaceProviderResult{From: from, To: to, Resources: []string{}, Data: []string{}}
	if from == to {
		return nil, fmt.Errorf("the providers are the same: %s", from)
	}
	settings, hasSettings := st.Providers[from]
	if hasSettings {
		if existing, ok := st.Providers[to]; ok && !reflect.DeepEqual(existing, settings) {
			return nil, fmt.Errorf("state already records settings for provider %s that differ from %s's; remove one with 'picklr state pull'/'push' first", to, from)
		}
	}
	for _, rs := range st.Resources {
		if usesProvider(rs, from) {
			rs.Provider = to
			res.Resources = append(res.Resources, rs.Address())
		}
	}
	for _, ds := range st.Data {
		if usesProvider(ds, from) {
			ds.Provider = to
			res.Data = append(res.Data, ds.Address())
		}
	}
	if len(res.Resources) == 0 && len(res.Data) == 0 && !hasSettings {
		return nil, fmt.Errorf("nothing in state uses provider %s", from)
	}
	if hasSettings {
		st.Providers[to] = settings
		delete(st.Providers, from)
		res.SettingsMoved = true
	}
	return res, nil
}

func runStateReplaceProvider(cmd *cobra.Command, args []string) error {
	if !replaceProviderDryRun {
		if err := requireApprovalFlag("state replace-provider", replaceProviderJSON, replaceProviderAutoApprove); err != nil {
			return err
		}
	}
	ctx := cmd.Context()
	mgr, err := loadStateMgr(ctx)
	if err != nil {
		return err
	}
	if !replaceProviderDryRun {
		unlock, err := lockState(cmd.Context(), mgr)
		if err != nil {
			return err
		}
		defer unlock()
	}
	st, err := mgr.Read(ctx)
	if err != nil {
		return fmt.Errorf("failed to read state: %w", err)
	}
	res, err := replaceProvider(st, args[0], args[1])
	if err != nil {
		return err
	}
	res.DryRun = replaceProviderDryRun

	if !replaceProviderJSON {
		verb := "Will change"
		if res.DryRun {
			verb = "Would change"
		}
		fmt.Printf("%s the provider of %d resource(s) and %d data source(s) from %s to %s:\n",
			verb, len(res.Resources), len(res.Data), res.From, res.To)
		for _, a := range append(append([]string{}, res.Resources...), res.Data...) {
			fmt.Printf("  %s\n", a)
		}
		if res.SettingsMoved {
			fmt.Printf("and move the provider settings state records for %s to %s.\n", res.From, res.To)
		}
	}
	if res.DryRun {
		if replaceProviderJSON {
			return printJSON(res)
		}
		fmt.Println("(dry run: state not changed)")
		return nil
	}
	if !replaceProviderAutoApprove {
		if err := confirm("Do you want to change the provider in state? (y/n): ", "replace-provider cancelled"); err != nil {
			return err
		}
	}
	st.Serial++
	if err := mgr.Write(ctx, st); err != nil {
		return fmt.Errorf("failed to write state: %w", err)
	}
	res.Serial = st.Serial
	if replaceProviderJSON {
		return printJSON(res)
	}
	fmt.Printf("Changed the provider from %s to %s (serial %d). Use provider %q in the configuration too.\n",
		res.From, res.To, st.Serial, res.To)
	return nil
}
