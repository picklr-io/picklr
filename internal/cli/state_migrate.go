package cli

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/picklr-io/picklr/internal/eval"
	"github.com/picklr-io/picklr/internal/ir"
	"github.com/picklr-io/picklr/internal/state"
	"github.com/spf13/cobra"
)

var (
	stateMigrateForce bool
	statePushForce    bool
)

var stateMigrateCmd = &cobra.Command{
	Use:   "migrate",
	Short: "Copy state to the backend the configuration now names",
	Long: `Copies the current workspace's state from the backend it was last kept in
(the local file by default) to the backend set in main.pkl, then records the
new backend. The previous copy is left in place.

The new backend must not already hold other state; --force overwrites it.`,
	Args: cobra.NoArgs,
	RunE: runStateMigrate,
}

var statePullCmd = &cobra.Command{
	Use:   "pull",
	Short: "Print the current state",
	Args:  cobra.NoArgs,
	RunE:  runStatePull,
}

var statePushCmd = &cobra.Command{
	Use:   "push <file>",
	Short: "Replace the current state with a state file",
	Long: `Writes a state file (as printed by "picklr state pull") to the configured
backend. It refuses to replace state with a different lineage or a higher
serial unless --force is given.`,
	Args: cobra.ExactArgs(1),
	RunE: runStatePush,
}

func init() {
	stateMigrateCmd.Flags().BoolVar(&stateMigrateForce, "force", false, "Overwrite state already in the new backend")
	statePushCmd.Flags().BoolVar(&statePushForce, "force", false, "Replace state with a different lineage or a higher serial")
	stateCmd.AddCommand(stateMigrateCmd, statePullCmd, statePushCmd)
}

func runStateMigrate(cmd *cobra.Command, args []string) error {
	ctx := cmd.Context()
	wd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("failed to get working directory: %w", err)
	}
	evaluator := eval.NewEvaluator(wd)
	cfg, err := evaluator.LoadConfig(ctx, "main.pkl", externalProps)
	if err != nil {
		return fmt.Errorf("failed to load config: %w", err)
	}

	prev, err := readBackendRecord(wd)
	if err != nil {
		return err
	}
	next := cfg.StateBackend
	if sameBackend(prev, next) {
		fmt.Printf("State is already kept in %s. Nothing to migrate.\n", describeBackend(next))
		return nil
	}

	ws := currentWorkspace()
	from, err := state.Open(prev, wd, ws, evaluator)
	if err != nil {
		return fmt.Errorf("failed to open %s: %w", describeBackend(prev), err)
	}
	to, err := state.Open(next, wd, ws, evaluator)
	if err != nil {
		return fmt.Errorf("failed to open %s: %w", describeBackend(next), err)
	}

	unlockFrom, err := lockState(cmd.Context(), from)
	if err != nil {
		return err
	}
	defer unlockFrom()
	unlockTo, err := lockState(cmd.Context(), to)
	if err != nil {
		return err
	}
	defer unlockTo()

	src, err := from.Read(ctx)
	if err != nil {
		return fmt.Errorf("failed to read state from %s: %w", describeBackend(prev), err)
	}
	dst, err := to.Read(ctx)
	if err != nil {
		return fmt.Errorf("failed to read state from %s: %w", describeBackend(next), err)
	}

	switch {
	case len(src.Resources) == 0:
		fmt.Printf("%s holds no resources; nothing to copy.\n", describeBackend(prev))
	case len(dst.Resources) > 0 && dst.Lineage == src.Lineage && dst.Serial >= src.Serial:
		fmt.Printf("%s already holds this state (serial %d); not copying.\n", describeBackend(next), dst.Serial)
	case len(dst.Resources) > 0 && !stateMigrateForce:
		return fmt.Errorf("%s already holds %d resource(s) of other state (lineage %s, serial %d); "+
			"pass --force to overwrite it with the %d resource(s) from %s",
			describeBackend(next), len(dst.Resources), dst.Lineage, dst.Serial, len(src.Resources), describeBackend(prev))
	default:
		if err := to.Write(ctx, src); err != nil {
			return fmt.Errorf("failed to write state to %s: %w", describeBackend(next), err)
		}
		fmt.Printf("Copied %d resource(s) from %s to %s.\n", len(src.Resources), describeBackend(prev), describeBackend(next))
	}

	if err := recordBackend(wd, next); err != nil {
		return err
	}
	if isLocalBackend(prev) && len(src.Resources) > 0 {
		fmt.Printf("The local copy is still at %s; delete it once you no longer need it.\n",
			filepath.Join(picklrDir(), filepath.Base(state.WorkspaceKey(state.DefaultLocalPath, ws))))
	}
	return nil
}

func runStatePull(cmd *cobra.Command, args []string) error {
	mgr, err := loadStateMgr(cmd.Context())
	if err != nil {
		return err
	}
	s, err := mgr.Read(cmd.Context())
	if err != nil {
		return fmt.Errorf("failed to read state: %w", err)
	}
	fmt.Print(state.SerializeState(s))
	return nil
}

func runStatePush(cmd *cobra.Command, args []string) error {
	ctx := cmd.Context()
	path, err := filepath.Abs(args[0])
	if err != nil {
		return err
	}
	wd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("failed to get working directory: %w", err)
	}
	evaluator := eval.NewEvaluator(wd)

	if _, err := os.Stat(path); err != nil {
		return fmt.Errorf("failed to read %s: %w", args[0], err)
	}
	pushed, err := state.NewManager(path, evaluator).Read(ctx)
	if err != nil {
		return fmt.Errorf("failed to read %s: %w", args[0], err)
	}

	mgr, err := openState(ctx, wd, evaluator, nil)
	if err != nil {
		return err
	}
	unlock, err := lockState(cmd.Context(), mgr)
	if err != nil {
		return err
	}
	defer unlock()

	current, err := mgr.Read(ctx)
	if err != nil {
		return fmt.Errorf("failed to read state: %w", err)
	}
	if err := checkPush(current, pushed); err != nil && !statePushForce {
		return fmt.Errorf("%w; pass --force to replace it anyway", err)
	}
	if err := mgr.Write(ctx, pushed); err != nil {
		return fmt.Errorf("failed to write state: %w", err)
	}
	fmt.Printf("Pushed %d resource(s) (serial %d).\n", len(pushed.Resources), pushed.Serial)
	return nil
}

// checkPush refuses to replace state with state from another lineage or
// with an older copy.
func checkPush(current, pushed *ir.State) error {
	if len(current.Resources) == 0 && current.Serial == 0 {
		return nil
	}
	if current.Lineage != "" && pushed.Lineage != current.Lineage {
		return fmt.Errorf("the pushed state has lineage %q but the current state has %q", pushed.Lineage, current.Lineage)
	}
	if pushed.Serial < current.Serial {
		return fmt.Errorf("the pushed state has serial %d, older than the current %d", pushed.Serial, current.Serial)
	}
	return nil
}
