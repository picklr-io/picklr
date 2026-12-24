package cli

import (
	"fmt"
	"os"

	"github.com/picklr-io/picklr/internal/eval"
	"github.com/picklr-io/picklr/internal/state"
	"github.com/spf13/cobra"
)

var stateLockInfoCmd = &cobra.Command{
	Use:   "lock-info",
	Short: "Show whether the state is locked, and by whom",
	Long: `Shows whether the current workspace's state is locked and, where the
backend records it (local lock file, S3 lock object or DynamoDB item, GCS
lock object), the lock ID, who took it and when. Nothing is changed.

It exits 0 whether or not the state is locked; with --check it exits 1 when
it is. The HTTP backend can't report its lock.`,
	Args: cobra.NoArgs,
	RunE: runStateLockInfo,
}

var stateLockInfoCheck bool

func init() {
	stateCmd.AddCommand(stateLockInfoCmd)
	stateLockInfoCmd.Flags().BoolVar(&stateJSON, "json", false, "Output in JSON format")
	stateLockInfoCmd.Flags().BoolVar(&stateLockInfoCheck, "check", false, "Exit 1 when the state is locked")
}

// lockInfoResult is state lock-info's JSON document.
type lockInfoResult struct {
	Workspace string `json:"workspace"`
	*state.LockStatus
}

func runStateLockInfo(cmd *cobra.Command, args []string) error {
	wd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("failed to get working directory: %w", err)
	}
	backend, err := openState(cmd.Context(), wd, eval.NewEvaluator(wd), nil)
	if err != nil {
		return err
	}
	if reason := state.UnlockedReason(backend); reason != "" {
		return fmt.Errorf("%s", reason)
	}
	inspector, ok := state.InspectLock(backend)
	if !ok {
		return fmt.Errorf("this backend can't report who holds its lock")
	}
	status, err := inspector.LockStatus(cmd.Context())
	if err != nil {
		return err
	}
	ws := currentWorkspace()
	if stateJSON {
		if err := printJSON(lockInfoResult{Workspace: ws, LockStatus: status}); err != nil {
			return err
		}
	} else {
		printLockInfo(ws, status)
	}
	if stateLockInfoCheck && status.Locked {
		return fmt.Errorf("the state of workspace %q is locked", ws)
	}
	return nil
}

func printLockInfo(ws string, s *state.LockStatus) {
	if !s.Locked {
		fmt.Printf("The state of workspace %q is not locked (%s).\n", ws, s.Where)
		return
	}
	fmt.Printf("The state of workspace %q is locked (%s).\n", ws, s.Where)
	for _, row := range [][2]string{{"ID", s.ID}, {"Who", s.Who}, {"Since", s.Created}} {
		if row[1] != "" {
			fmt.Printf("  %-6s %s\n", row[0]+":", row[1])
		}
	}
	if s.Stale {
		fmt.Println("Its holder has exited, so the next command that changes state clears it.")
	} else if s.ID != "" {
		fmt.Printf("If no picklr command is running, release it with: picklr force-unlock %s\n", s.ID)
	}
}
