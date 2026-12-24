package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/picklr-io/picklr/internal/eval"
	"github.com/picklr-io/picklr/internal/ir"
	"github.com/picklr-io/picklr/internal/state"
	"github.com/spf13/cobra"
)

var workspaceCmd = &cobra.Command{
	Use:   "workspace",
	Short: "Manage workspaces",
	Long: `Workspaces allow you to manage multiple distinct sets of infrastructure
resources with the same configuration. Each workspace has its own state: a
".<name>" suffix is added to the backend's state file or object key, so
workspaces work with the local, s3 and gcs backends.

The default workspace is called "default".`,
}

var workspaceListCmd = &cobra.Command{
	Use:   "list",
	Short: "List workspaces",
	RunE:  runWorkspaceList,
}

var workspaceNewCmd = &cobra.Command{
	Use:   "new <name>",
	Short: "Create a new workspace",
	Args:  cobra.ExactArgs(1),
	RunE:  runWorkspaceNew,
}

var workspaceSelectCmd = &cobra.Command{
	Use:   "select <name>",
	Short: "Switch to another workspace",
	Args:  cobra.ExactArgs(1),
	RunE:  runWorkspaceSelect,
}

var workspaceDeleteCmd = &cobra.Command{
	Use:   "delete <name>",
	Short: "Delete a workspace",
	Args:  cobra.ExactArgs(1),
	RunE:  runWorkspaceDelete,
}

var workspaceShowCmd = &cobra.Command{
	Use:   "show",
	Short: "Show the current workspace name",
	RunE:  runWorkspaceShow,
}

func init() {
	workspaceCmd.AddCommand(workspaceListCmd)
	workspaceCmd.AddCommand(workspaceNewCmd)
	workspaceCmd.AddCommand(workspaceSelectCmd)
	workspaceCmd.AddCommand(workspaceDeleteCmd)
	workspaceCmd.AddCommand(workspaceShowCmd)
	workspaceDeleteCmd.Flags().BoolVarP(&workspaceDeleteForce, "force", "f", false, "Delete the workspace even if its state still has resources")
	workspaceListCmd.Flags().BoolVar(&workspaceJSON, "json", false, "Print the workspaces and the current one as JSON")
	workspaceShowCmd.Flags().BoolVar(&workspaceJSON, "json", false, "Print the current workspace and what selected it as JSON")
}

// workspaceJSON is workspace list/show --json.
var workspaceJSON bool

// workspaceSource says what selected the current workspace: "env"
// (PICKLR_WORKSPACE), "file" (.picklr/workspace) or "default".
func workspaceSource() string {
	if envWorkspace() != "" {
		return "env"
	}
	if data, err := os.ReadFile(workspaceFile()); err == nil && strings.TrimSpace(string(data)) != "" {
		return "file"
	}
	return "default"
}

func picklrDir() string {
	return ".picklr"
}

func workspaceFile() string {
	return filepath.Join(picklrDir(), "workspace")
}

// workspaceEnv overrides the selected workspace for every command, so
// parallel CI jobs sharing a checkout don't race on .picklr/workspace.
const workspaceEnv = "PICKLR_WORKSPACE"

// envWorkspace is the workspace PICKLR_WORKSPACE names, or "".
func envWorkspace() string {
	return strings.TrimSpace(os.Getenv(workspaceEnv))
}

// checkWorkspaceEnv rejects a PICKLR_WORKSPACE that isn't a valid name.
func checkWorkspaceEnv() error {
	ws := envWorkspace()
	if ws == "" || ws == state.DefaultWorkspace {
		return nil
	}
	if err := validWorkspaceName(ws); err != nil {
		return fmt.Errorf("%s: %w", workspaceEnv, err)
	}
	return nil
}

func currentWorkspace() string {
	if ws := envWorkspace(); ws != "" {
		return ws
	}
	data, err := os.ReadFile(workspaceFile())
	if err != nil {
		return "default"
	}
	ws := strings.TrimSpace(string(data))
	if ws == "" {
		return "default"
	}
	return ws
}

// WorkspaceStatePath returns the state file path for the current workspace.
func WorkspaceStatePath() string {
	ws := currentWorkspace()
	if ws == "default" {
		return filepath.Join(picklrDir(), "state.pkl")
	}
	return filepath.Join(picklrDir(), fmt.Sprintf("state.%s.pkl", ws))
}

var workspaceDeleteForce bool

// workspaceBackend returns the backend settings and evaluator the workspace
// commands act on, for the configuration in the working directory.
func workspaceBackend(cmd *cobra.Command) (string, *eval.Evaluator, map[string]string, error) {
	wd, err := os.Getwd()
	if err != nil {
		return "", nil, nil, fmt.Errorf("failed to get working directory: %w", err)
	}
	evaluator := eval.NewEvaluator(wd)
	settings, err := backendSettings(cmd.Context(), wd, evaluator, nil)
	if err != nil {
		return "", nil, nil, err
	}
	return wd, evaluator, settings, nil
}

func runWorkspaceList(cmd *cobra.Command, args []string) error {
	wd, evaluator, settings, err := workspaceBackend(cmd)
	if err != nil {
		return err
	}
	workspaces, err := state.ListWorkspaces(cmd.Context(), settings, wd, evaluator)
	if err != nil {
		return err
	}

	current := currentWorkspace()
	if workspaceJSON {
		if workspaces == nil {
			workspaces = []string{}
		}
		return printJSON(struct {
			Workspaces []string `json:"workspaces"`
			Current    string   `json:"current"`
			Source     string   `json:"selected_by"`
		}{workspaces, current, workspaceSource()})
	}
	for _, ws := range workspaces {
		if ws == current {
			fmt.Printf("* %s\n", ws)
		} else {
			fmt.Printf("  %s\n", ws)
		}
	}
	return nil
}

func validWorkspaceName(name string) error {
	if name == "" || strings.ContainsAny(name, `/\`) || strings.HasPrefix(name, ".") || strings.HasSuffix(name, ".lock") {
		return fmt.Errorf("invalid workspace name %q", name)
	}
	return nil
}

func runWorkspaceNew(cmd *cobra.Command, args []string) error {
	name := args[0]
	if name == state.DefaultWorkspace {
		return fmt.Errorf("cannot create a workspace named 'default' - it already exists")
	}
	if err := validWorkspaceName(name); err != nil {
		return err
	}
	ctx := cmd.Context()
	wd, evaluator, settings, err := workspaceBackend(cmd)
	if err != nil {
		return err
	}
	exists, err := state.WorkspaceExists(ctx, settings, wd, name, evaluator)
	if err != nil {
		return err
	}
	if exists {
		return fmt.Errorf("workspace %q already exists", name)
	}

	backend, err := state.Open(settings, wd, name, evaluator)
	if err != nil {
		return err
	}
	if err := backend.Write(ctx, &ir.State{Version: 1, Lineage: state.NewLineage()}); err != nil {
		return fmt.Errorf("failed to create workspace state: %w", err)
	}
	if ws := envWorkspace(); ws != "" {
		fmt.Printf("Created workspace %q (%s=%s still selects the workspace)\n", name, workspaceEnv, ws)
		return nil
	}
	if err := switchWorkspace(name); err != nil {
		return err
	}

	fmt.Printf("Created and switched to workspace %q\n", name)
	return nil
}

func switchWorkspace(name string) error {
	if err := os.MkdirAll(picklrDir(), 0o755); err != nil {
		return fmt.Errorf("failed to switch workspace: %w", err)
	}
	if err := os.WriteFile(workspaceFile(), []byte(name), 0o644); err != nil {
		return fmt.Errorf("failed to switch workspace: %w", err)
	}
	return nil
}

func runWorkspaceSelect(cmd *cobra.Command, args []string) error {
	name := args[0]
	if ws := envWorkspace(); ws != "" {
		return fmt.Errorf("%s is set (to %q), which selects the workspace; unset it to use workspace select", workspaceEnv, ws)
	}
	wd, evaluator, settings, err := workspaceBackend(cmd)
	if err != nil {
		return err
	}
	exists, err := state.WorkspaceExists(cmd.Context(), settings, wd, name, evaluator)
	if err != nil {
		return err
	}
	if !exists {
		return fmt.Errorf("workspace %q does not exist", name)
	}
	if err := switchWorkspace(name); err != nil {
		return err
	}

	fmt.Printf("Switched to workspace %q\n", name)
	return nil
}

func runWorkspaceDelete(cmd *cobra.Command, args []string) (err error) {
	name := args[0]
	if name == state.DefaultWorkspace {
		return fmt.Errorf("cannot delete the default workspace")
	}
	if currentWorkspace() == name {
		return fmt.Errorf("cannot delete the currently active workspace %q - switch to another workspace first", name)
	}

	ctx := cmd.Context()
	wd, evaluator, settings, err := workspaceBackend(cmd)
	if err != nil {
		return err
	}
	exists, err := state.WorkspaceExists(ctx, settings, wd, name, evaluator)
	if err != nil {
		return err
	}
	if !exists {
		return fmt.Errorf("workspace %q does not exist", name)
	}

	backend, err := state.Open(settings, wd, name, evaluator)
	if err != nil {
		return err
	}
	unlock, err := lockState(cmd.Context(), backend)
	if err != nil {
		return err
	}
	defer func() {
		if uerr := unlock(); uerr != nil && err == nil {
			err = uerr
		}
	}()

	st, err := backend.Read(ctx)
	if err != nil {
		return fmt.Errorf("failed to read workspace %q state: %w", name, err)
	}
	if n := len(st.Resources); n > 0 && !workspaceDeleteForce {
		return fmt.Errorf("workspace %q still manages %d resource(s); run `picklr destroy` in it first, or pass --force to forget them", name, n)
	}

	// Logged under the workspace deleted, not the current one.
	noteAudit().Workspace = name
	if err := state.DeleteWorkspaceState(ctx, settings, wd, name, evaluator); err != nil {
		return err
	}

	fmt.Printf("Deleted workspace %q\n", name)
	return nil
}

func runWorkspaceShow(cmd *cobra.Command, args []string) error {
	if workspaceJSON {
		return printJSON(struct {
			Name   string `json:"name"`
			Source string `json:"selected_by"`
		}{currentWorkspace(), workspaceSource()})
	}
	fmt.Println(currentWorkspace())
	if envWorkspace() != "" {
		fmt.Fprintf(os.Stderr, "(selected by %s)\n", workspaceEnv)
	}
	return nil
}
