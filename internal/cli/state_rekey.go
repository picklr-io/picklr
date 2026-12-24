package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/picklr-io/picklr/internal/eval"
	"github.com/picklr-io/picklr/internal/state"
	"github.com/spf13/cobra"
)

// oldKeyEnv holds the key the state is encrypted with now, for state rekey.
const oldKeyEnv = "PICKLR_STATE_ENCRYPTION_KEY_OLD"

var stateRekeyCmd = &cobra.Command{
	Use:   "rekey",
	Short: "Re-encrypt the state and its backups with a new key",
	Long: `Reads the current workspace's state and its local backups with the key in
PICKLR_STATE_ENCRYPTION_KEY_OLD (leave it unset for state that isn't
encrypted yet) and writes them encrypted with PICKLR_STATE_ENCRYPTION_KEY,
under the state lock. With --decrypt they are written in plain text instead.

Nothing else changes: the serial stays the same, so saved plans stay valid
(re-save them to encrypt them with the new key). It acts on the current
workspace, or on every workspace with --all-workspaces. State the new key
already opens is skipped, so an interrupted rekey can be run again.

  PICKLR_STATE_ENCRYPTION_KEY_OLD=old PICKLR_STATE_ENCRYPTION_KEY=new picklr state rekey`,
	Args: cobra.NoArgs,
	RunE: runStateRekey,
}

var (
	stateRekeyDecrypt       bool
	stateRekeyAutoApprove   bool
	stateRekeyAllWorkspaces bool
)

func init() {
	stateCmd.AddCommand(stateRekeyCmd)
	stateRekeyCmd.Flags().BoolVar(&stateRekeyDecrypt, "decrypt", false, "Write the state in plain text instead of with a new key")
	stateRekeyCmd.Flags().BoolVar(&stateRekeyAllWorkspaces, "all-workspaces", false, "Rekey every workspace the backend holds, each under its own lock")
	stateRekeyCmd.Flags().BoolVar(&stateRekeyAutoApprove, "auto-approve", false, "Skip interactive approval")
}

func runStateRekey(cmd *cobra.Command, args []string) error {
	oldKey, err := state.KeyFromEnv(oldKeyEnv)
	if err != nil {
		return err
	}
	newKey, err := state.KeyFromEnv(state.EncryptionKeyEnvVar)
	if err != nil {
		return err
	}
	switch {
	case stateRekeyDecrypt && newKey != "":
		return fmt.Errorf("--decrypt writes plain text: unset %s", state.KeyHint())
	case !stateRekeyDecrypt && newKey == "":
		return fmt.Errorf("set %s to the new key (and %s_OLD to the current one), or pass --decrypt", state.KeyHint(), state.EncryptionKeyEnvVar)
	case stateRekeyDecrypt && oldKey == "":
		return fmt.Errorf("set %s to the key the state is encrypted with", oldKeyEnv)
	case !stateRekeyDecrypt && oldKey == newKey:
		return fmt.Errorf("%s and %s are the same key", oldKeyEnv, state.EncryptionKeyEnvVar)
	}
	wd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("failed to get working directory: %w", err)
	}
	ctx := cmd.Context()
	evaluator := eval.NewEvaluator(wd)

	workspaces := []string{currentWorkspace()}
	if stateRekeyAllWorkspaces {
		settings, err := backendSettings(ctx, wd, evaluator, nil)
		if err != nil {
			return err
		}
		workspaces, err = state.ListWorkspaces(ctx, settings, wd, evaluator)
		if errors.Is(err, state.ErrWorkspacesUnsupported) {
			workspaces = []string{state.DefaultWorkspace}
		} else if err != nil {
			return err
		}
	}

	target := "the new key"
	if stateRekeyDecrypt {
		target = "plain text"
	}
	if !stateRekeyAutoApprove {
		q := fmt.Sprintf("Write the state of workspace(s) %s and their backups with %s? Keep the key: without it the state can't be read. (y/n): ",
			strings.Join(workspaces, ", "), target)
		if err := confirm(q, "rekey cancelled"); err != nil {
			return err
		}
	}

	// openState and backupDir go by the current workspace, which
	// PICKLR_WORKSPACE sets.
	prevWorkspace, hadWorkspace := os.LookupEnv(workspaceEnv)
	defer func() {
		if hadWorkspace {
			os.Setenv(workspaceEnv, prevWorkspace)
		} else {
			os.Unsetenv(workspaceEnv)
		}
	}()
	for _, ws := range workspaces {
		os.Setenv(workspaceEnv, ws)
		msg, err := rekeyWorkspace(ctx, wd, evaluator, oldKey, newKey)
		if err != nil {
			if len(workspaces) > 1 {
				return fmt.Errorf("workspace %q: %w", ws, err)
			}
			return err
		}
		fmt.Printf("Workspace %q: %s\n", ws, msg)
	}
	return nil
}

// rekeyWorkspace rewrites the current workspace's state and backups with
// newKey under the state lock, and says what it did. State that newKey
// already opens is left as it is (its backups are still rekeyed), so an
// interrupted rekey can be run again.
func rekeyWorkspace(ctx context.Context, wd string, evaluator *eval.Evaluator, oldKey, newKey string) (string, error) {
	mgr, err := openState(ctx, wd, evaluator, nil)
	if err != nil {
		return "", err
	}
	unlock, err := lockState(ctx, mgr)
	if err != nil {
		return "", err
	}
	defer unlock()

	target := "the new key"
	if newKey == "" {
		target = "plain text"
	}
	dir := backupDir(wd, currentWorkspace())

	// The backend reads and writes with state.EncryptionKey: the old key to
	// read, the new one to write.
	restore := state.UseKey(oldKey)
	defer func() { restore() }()
	current, readErr := mgr.Read(ctx)
	if readErr != nil {
		restore()
		restore = state.UseKey(newKey)
		if _, err := mgr.Read(ctx); err == nil {
			n, err := rekeyBackups(dir, oldKey, newKey)
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("state already written with %s; rewrote %d backup(s)", target, n), nil
		}
		if oldKey == "" {
			return "", fmt.Errorf("failed to read state: %w (set %s if it is encrypted)", readErr, oldKeyEnv)
		}
		return "", fmt.Errorf("failed to read state with %s: %w", oldKeyEnv, readErr)
	}

	n, err := rekeyBackups(dir, oldKey, newKey)
	if err != nil {
		return "", err
	}
	if current.Serial == 0 && len(current.Resources) == 0 && len(current.Data) == 0 && len(current.Outputs) == 0 {
		return fmt.Sprintf("no state to rewrite; rewrote %d backup(s)", n), nil
	}
	// The content doesn't change, so the write needs no backup of its own
	// (which would read the state with the new key, and fail).
	backedUp.Lock()
	backedUp.dirs[dir] = true
	backedUp.Unlock()
	restore()
	restore = state.UseKey(newKey)
	if err := mgr.Write(ctx, current); err != nil {
		return "", fmt.Errorf("failed to write state: %w", err)
	}
	if _, err := mgr.Read(ctx); err != nil {
		return "", fmt.Errorf("state was written but can't be read back: %w", err)
	}
	return fmt.Sprintf("wrote state (serial %d) and %d backup(s) with %s", current.Serial, n, target), nil
}

// rekeyBackups rewrites every backup in dir with newKey (plain text when it
// is empty), reading each with oldKey. A backup that newKey already opens
// (from an earlier, interrupted rekey) is left as it is.
func rekeyBackups(dir, oldKey, newKey string) (int, error) {
	serials, err := backupSerials(dir)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, serial := range serials {
		path := backupFile(dir, serial)
		data, err := os.ReadFile(path)
		if err != nil {
			return n, err
		}
		plain, err := state.DecryptWith(data, oldKey)
		if err != nil || (oldKey == "" && state.IsEncrypted(data)) {
			if newKey != "" && state.IsEncrypted(data) {
				if _, err2 := state.DecryptWith(data, newKey); err2 == nil {
					continue
				}
			}
			return n, fmt.Errorf("failed to read backup %s with %s: %v", path, oldKeyEnv, err)
		}
		out := plain
		if newKey != "" {
			if out, err = state.EncryptWith(plain, newKey); err != nil {
				return n, err
			}
		}
		if err := state.WritePrivateFile(path, out); err != nil {
			return n, fmt.Errorf("failed to write backup %s: %w", path, err)
		}
		n++
	}
	return n, nil
}
