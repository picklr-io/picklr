package cli

import (
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/picklr-io/picklr/internal/eval"
	"github.com/picklr-io/picklr/internal/state"
	"github.com/spf13/cobra"
)

var stateBackupsCmd = &cobra.Command{
	Use:   "backups",
	Short: "List the backups of the current workspace's state",
	Long: `Lists the backups Picklr kept of the current workspace's state, newest
first: each command that writes state first keeps the state it replaces in
.picklr/backups/<workspace>/. Restore one with 'picklr state restore <serial>'.`,
	Args: cobra.NoArgs,
	RunE: runStateBackups,
}

var stateRestoreCmd = &cobra.Command{
	Use:   "restore <serial>",
	Short: "Make a state backup the current state",
	Long: `Writes the backup with the given serial (see 'picklr state backups') back
as the current workspace's state, under a new serial, so plans saved before
are stale. The state it replaces is backed up in turn, so a restore can be
undone. Infrastructure is not changed: run 'picklr plan' afterwards to see
how it differs from the restored state.

A backup of another state lineage is refused unless --force is given.`,
	Args: cobra.ExactArgs(1),
	RunE: runStateRestore,
}

var (
	stateRestoreAutoApprove bool
	stateRestoreForce       bool
)

func init() {
	stateCmd.AddCommand(stateBackupsCmd)
	stateCmd.AddCommand(stateRestoreCmd)
	stateBackupsCmd.Flags().BoolVar(&stateJSON, "json", false, "Output in JSON format")
	stateRestoreCmd.Flags().BoolVar(&stateRestoreAutoApprove, "auto-approve", false, "Skip interactive approval")
	stateRestoreCmd.Flags().BoolVar(&stateRestoreForce, "force", false, "Restore a backup of another state lineage")
}

// stateBackupJSON is a backup as state backups --json prints it.
type stateBackupJSON struct {
	Serial    int       `json:"serial"`
	Time      time.Time `json:"time"`
	Lineage   string    `json:"lineage,omitempty"`
	Resources int       `json:"resources"`
	Path      string    `json:"path"`
	// Error says why the backup couldn't be read (e.g. it is encrypted
	// and no key is set); Lineage and Resources are then unknown.
	Error string `json:"error,omitempty"`
}

func runStateBackups(cmd *cobra.Command, args []string) error {
	wd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("failed to get working directory: %w", err)
	}
	dir := backupDir(wd, currentWorkspace())
	serials, err := backupSerials(dir)
	if err != nil {
		return err
	}
	evaluator := eval.NewEvaluator(wd)
	backups := make([]stateBackupJSON, 0, len(serials))
	for i := len(serials) - 1; i >= 0; i-- {
		path := backupFile(dir, serials[i])
		b := stateBackupJSON{Serial: serials[i], Path: path}
		if info, err := os.Stat(path); err == nil {
			b.Time = info.ModTime().UTC().Truncate(time.Second)
		}
		st, err := state.NewManager(path, evaluator).Read(cmd.Context())
		if err != nil {
			b.Error = err.Error()
		} else {
			b.Lineage = st.Lineage
			b.Resources = len(st.Resources)
		}
		backups = append(backups, b)
	}

	if stateJSON {
		return printJSON(backups)
	}
	if len(backups) == 0 {
		fmt.Printf("No state backups for workspace %q.\n", currentWorkspace())
		return nil
	}
	for _, b := range backups {
		if b.Error != "" {
			fmt.Printf("serial %-5d %s  unreadable: %s\n", b.Serial, b.Time.Local().Format(time.DateTime), b.Error)
			continue
		}
		fmt.Printf("serial %-5d %s  %d resource(s)\n", b.Serial, b.Time.Local().Format(time.DateTime), b.Resources)
	}
	return nil
}

func runStateRestore(cmd *cobra.Command, args []string) error {
	serial, err := strconv.Atoi(args[0])
	if err != nil {
		return fmt.Errorf("invalid serial %q: give the serial 'picklr state backups' lists", args[0])
	}
	wd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("failed to get working directory: %w", err)
	}
	ctx := cmd.Context()
	evaluator := eval.NewEvaluator(wd)
	path := backupFile(backupDir(wd, currentWorkspace()), serial)
	if _, err := os.Stat(path); err != nil {
		return fmt.Errorf("no backup with serial %d in workspace %q (see 'picklr state backups')", serial, currentWorkspace())
	}
	backup, err := state.NewManager(path, evaluator).Read(ctx)
	if err != nil {
		return fmt.Errorf("failed to read backup: %w", err)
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
	if current.Lineage != "" && backup.Lineage != "" && current.Lineage != backup.Lineage && !stateRestoreForce {
		return fmt.Errorf("backup %d is of another state (lineage %s, current %s); use --force to restore it anyway",
			serial, backup.Lineage, current.Lineage)
	}

	if !stateRestoreAutoApprove {
		q := fmt.Sprintf("Replace the current state (serial %d, %d resource(s)) with backup %d (%d resource(s))? (y/n): ",
			current.Serial, len(current.Resources), serial, len(backup.Resources))
		if err := confirm(q, "restore cancelled"); err != nil {
			return err
		}
	}

	backup.Serial = current.Serial + 1
	if backup.Lineage == "" {
		backup.Lineage = current.Lineage
	}
	if err := mgr.Write(ctx, backup); err != nil {
		return fmt.Errorf("failed to write state: %w", err)
	}
	fmt.Printf("Restored backup %d as serial %d (%d resource(s)). Run 'picklr plan' to compare it with your infrastructure.\n",
		serial, backup.Serial, len(backup.Resources))
	return nil
}
