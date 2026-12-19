package cli

import (
	"fmt"
	"os"

	"github.com/picklr-io/picklr/internal/eval"
	"github.com/spf13/cobra"
)

var forceUnlockYes bool

var forceUnlockCmd = &cobra.Command{
	Use:   "force-unlock <lock-id>",
	Short: "Release a state lock left behind by another process",
	Long: `Releases the state lock with the given ID, as reported by a command that
found state locked. Only do this when no other picklr command is running
against the same state: two writers can corrupt it.`,
	Args: cobra.ExactArgs(1),
	RunE: runForceUnlock,
}

func init() {
	forceUnlockCmd.Flags().BoolVarP(&forceUnlockYes, "force", "f", false, "Don't ask for confirmation")
}

func runForceUnlock(cmd *cobra.Command, args []string) error {
	wd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("failed to get working directory: %w", err)
	}
	mgr, err := openState(cmd.Context(), wd, eval.NewEvaluator(wd), nil)
	if err != nil {
		return err
	}

	if !forceUnlockYes {
		fmt.Printf("Release state lock %s? Only do this if no other picklr command is running. (y/n): ", args[0])
		var response string
		fmt.Scanln(&response)
		if response != "y" && response != "yes" {
			fmt.Println("Cancelled.")
			return nil
		}
	}
	if err := mgr.ForceUnlock(args[0]); err != nil {
		return err
	}
	fmt.Println("State lock released.")
	return nil
}
