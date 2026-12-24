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

var stateEncryptionCmd = &cobra.Command{
	Use:   "encryption",
	Short: "Report how the state and its backups are encrypted",
	Long: `Reports, for the current workspace's state (or every workspace's, with
--all-workspaces) and each of its local backups,
whether it is plain text, encrypted in the legacy v1 format or in the
current v2 format, and whether the key in PICKLR_STATE_ENCRYPTION_KEY (or
PICKLR_STATE_ENCRYPTION_KEY_FILE) opens it. Nothing is changed.

With --check it exits with an error when any file isn't v2 with the current
key while a key is set, or can't be opened, so CI can enforce encryption
after a rotation. Fix what it reports with 'picklr state rekey'.`,
	Args: cobra.NoArgs,
	RunE: runStateEncryption,
}

var (
	stateEncryptionCheck         bool
	stateEncryptionAllWorkspaces bool
)

func init() {
	stateCmd.AddCommand(stateEncryptionCmd)
	stateEncryptionCmd.Flags().BoolVar(&stateJSON, "json", false, "Output in JSON format")
	stateEncryptionCmd.Flags().BoolVar(&stateEncryptionCheck, "check", false, "Fail unless every file is v2 with the current key (or plain while no key is set)")
	stateEncryptionCmd.Flags().BoolVar(&stateEncryptionAllWorkspaces, "all-workspaces", false, "Report every workspace the backend holds (--json prints an array)")
}

// encryptionEntry is one file as state encryption reports it.
type encryptionEntry struct {
	File   string `json:"file"`
	Serial *int   `json:"serial,omitempty"`
	// Format is plain, v1, v2 or unknown (a newer format).
	Format string `json:"format"`
	Opens  bool   `json:"opens"`
	Error  string `json:"error,omitempty"`
	// OK is false when --check would fail because of this file.
	OK bool `json:"ok"`
}

type encryptionReport struct {
	Workspace string            `json:"workspace"`
	KeySet    bool              `json:"key_set"`
	Files     []encryptionEntry `json:"files"`
	OK        bool              `json:"ok"`
}

func runStateEncryption(cmd *cobra.Command, args []string) error {
	key, err := state.EncryptionKey()
	if err != nil {
		return err
	}
	wd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("failed to get working directory: %w", err)
	}
	ctx := cmd.Context()
	evaluator := eval.NewEvaluator(wd)
	settings, err := backendSettings(ctx, wd, evaluator, nil)
	if err != nil {
		return err
	}
	workspaces := []string{currentWorkspace()}
	if stateEncryptionAllWorkspaces {
		workspaces, err = state.ListWorkspaces(ctx, settings, wd, evaluator)
		if errors.Is(err, state.ErrWorkspacesUnsupported) {
			workspaces = []string{state.DefaultWorkspace}
		} else if err != nil {
			return err
		}
	}

	reports := make([]encryptionReport, 0, len(workspaces))
	for _, ws := range workspaces {
		report, err := workspaceEncryption(ctx, settings, wd, ws, evaluator, key)
		if err != nil {
			return fmt.Errorf("workspace %q: %w", ws, err)
		}
		reports = append(reports, report)
	}

	switch {
	case stateJSON && stateEncryptionAllWorkspaces:
		if err := printJSON(reports); err != nil {
			return err
		}
	case stateJSON:
		if err := printJSON(reports[0]); err != nil {
			return err
		}
	default:
		for i, r := range reports {
			if i > 0 {
				fmt.Println()
			}
			printEncryptionReport(r)
		}
	}
	if !stateEncryptionCheck {
		return nil
	}
	bad, badWorkspaces := 0, []string{}
	for _, r := range reports {
		if r.OK {
			continue
		}
		badWorkspaces = append(badWorkspaces, fmt.Sprintf("%q", r.Workspace))
		for _, f := range r.Files {
			if !f.OK {
				bad++
			}
		}
	}
	if bad == 0 {
		return nil
	}
	label := "workspace"
	if len(badWorkspaces) > 1 {
		label = "workspaces"
	}
	return fmt.Errorf("%d file(s) in %s %s aren't encrypted as expected: run 'picklr state rekey'", bad, label, strings.Join(badWorkspaces, ", "))
}

// workspaceEncryption reports how one workspace's state and backups are
// stored.
func workspaceEncryption(ctx context.Context, settings map[string]string, wd, ws string, evaluator *eval.Evaluator, key string) (encryptionReport, error) {
	report := encryptionReport{Workspace: ws, KeySet: key != "", Files: []encryptionEntry{}, OK: true}
	backend, err := state.Open(settings, wd, ws, evaluator)
	if err != nil {
		return report, err
	}
	raw, ok := backend.(state.RawReader)
	if !ok {
		return report, fmt.Errorf("this backend can't report how its state is stored")
	}
	add := func(e encryptionEntry) {
		report.OK = report.OK && e.OK
		report.Files = append(report.Files, e)
	}
	data, err := raw.ReadRaw(ctx)
	if err != nil {
		return report, err
	}
	if data != nil {
		add(classifyEncryption("state", nil, data, key))
	}
	dir := backupDir(wd, ws)
	serials, err := backupSerials(dir)
	if err != nil {
		return report, err
	}
	for i := len(serials) - 1; i >= 0; i-- {
		serial := serials[i]
		data, err := os.ReadFile(backupFile(dir, serial))
		if err != nil {
			return report, err
		}
		add(classifyEncryption(fmt.Sprintf("backup %d", serial), &serial, data, key))
	}
	return report, nil
}

func classifyEncryption(name string, serial *int, data []byte, key string) encryptionEntry {
	e := encryptionEntry{File: name, Serial: serial}
	switch state.EncryptionVersion(data) {
	case 2:
		e.Format = "v2"
	case 1:
		e.Format = "v1"
	default:
		if state.IsEncrypted(data) {
			e.Format = "unknown"
		} else {
			e.Format = "plain"
		}
	}
	switch {
	case e.Format == "plain":
		e.Opens = true
		e.OK = key == ""
		if !e.OK {
			e.Error = "not encrypted"
		}
	case key == "":
		e.Error = "encrypted, and no key is set"
	default:
		if _, err := state.DecryptWith(data, key); err != nil {
			e.Error = err.Error()
		} else {
			e.Opens = true
			e.OK = e.Format == "v2"
			if !e.OK {
				e.Error = "legacy v1 format"
			}
		}
	}
	return e
}

func printEncryptionReport(r encryptionReport) {
	keyNote := "not set"
	if r.KeySet {
		keyNote = "set"
	}
	fmt.Printf("Workspace %q, encryption key %s.\n", r.Workspace, keyNote)
	if len(r.Files) == 0 {
		fmt.Println("No state or backups yet.")
		return
	}
	width := 0
	for _, f := range r.Files {
		width = max(width, len(f.File))
	}
	for _, f := range r.Files {
		status := colorize("\033[32m") + "ok" + colorize("\033[0m")
		if !f.OK {
			status = colorize("\033[31m") + f.Error + colorize("\033[0m")
		}
		fmt.Printf("  %-*s  %-7s  %s\n", width, f.File, f.Format, status)
	}
	if !r.OK {
		fmt.Println("Run 'picklr state rekey' to rewrite these with the current key (see 'picklr state rekey --help').")
	}
}
