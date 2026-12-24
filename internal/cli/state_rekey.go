package cli

import (
	"fmt"
	"os"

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
(re-save them to encrypt them with the new key). Run it once per workspace.

  PICKLR_STATE_ENCRYPTION_KEY_OLD=old PICKLR_STATE_ENCRYPTION_KEY=new picklr state rekey`,
	Args: cobra.NoArgs,
	RunE: runStateRekey,
}

var (
	stateRekeyDecrypt     bool
	stateRekeyAutoApprove bool
)

func init() {
	stateCmd.AddCommand(stateRekeyCmd)
	stateRekeyCmd.Flags().BoolVar(&stateRekeyDecrypt, "decrypt", false, "Write the state in plain text instead of with a new key")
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
	mgr, err := openState(ctx, wd, evaluator, nil)
	if err != nil {
		return err
	}
	unlock, err := lockState(mgr)
	if err != nil {
		return err
	}
	defer unlock()

	// The backend reads and writes with state.EncryptionKey: the old key to
	// read, the new one to write.
	restore := state.UseKey(oldKey)
	defer func() { restore() }()
	current, err := mgr.Read(ctx)
	if err != nil {
		if oldKey == "" {
			return fmt.Errorf("failed to read state: %w (set %s if it is encrypted)", err, oldKeyEnv)
		}
		return fmt.Errorf("failed to read state with %s: %w", oldKeyEnv, err)
	}

	target := "the new key"
	if stateRekeyDecrypt {
		target = "plain text"
	}
	if !stateRekeyAutoApprove {
		q := fmt.Sprintf("Write workspace %q's state (serial %d) and its backups with %s? Keep the key: without it the state can't be read. (y/n): ",
			currentWorkspace(), current.Serial, target)
		if err := confirm(q, "rekey cancelled"); err != nil {
			return err
		}
	}

	dir := backupDir(wd, currentWorkspace())
	n, err := rekeyBackups(dir, oldKey, newKey)
	if err != nil {
		return err
	}
	// The content doesn't change, so the write needs no backup of its own
	// (which would read the state with the new key, and fail).
	backedUp.Lock()
	backedUp.dirs[dir] = true
	backedUp.Unlock()
	restore()
	restore = state.UseKey(newKey)
	if err := mgr.Write(ctx, current); err != nil {
		return fmt.Errorf("failed to write state: %w", err)
	}
	if _, err := mgr.Read(ctx); err != nil {
		return fmt.Errorf("state was written but can't be read back: %w", err)
	}
	fmt.Printf("Wrote workspace %q's state (serial %d) and %d backup(s) with %s.\n", currentWorkspace(), current.Serial, n, target)
	return nil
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
