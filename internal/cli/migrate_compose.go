package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/picklr-io/picklr/internal/compose"
	"github.com/picklr-io/picklr/internal/state"
	"github.com/picklr-io/picklr/providers/docker"
	"github.com/spf13/cobra"
)

var migrateComposeCmd = &cobra.Command{
	Use:   "migrate-from-compose [compose-file]",
	Short: "Convert a Docker Compose file into a Picklr configuration",
	Long: `Reads a Docker Compose file and writes a main.pkl that manages the same
containers, networks and volumes with the Docker provider.

Without an argument it looks for compose.yaml, compose.yml,
docker-compose.yaml or docker-compose.yml in the current directory.
Variables are interpolated from the environment and the .env file beside
the compose file, as Compose does. Names follow Compose's (networks and
volumes <project>_<name>, containers container_name or
<project>-<service>-1), so the result can adopt what Compose created.
Settings that can't be converted are listed as comments at the top of the
file (and in --json output). With --import, resources that exist already
get imports entries, so the first apply adopts them.

Example:
  picklr migrate-from-compose
  picklr migrate-from-compose docker-compose.prod.yml -o prod/main.pkl
  picklr migrate-from-compose --stdout
  picklr migrate-from-compose --import`,
	Args: cobra.MaximumNArgs(1),
	RunE: runMigrateCompose,
}

var (
	composeOutput  string
	composeProject string
	composeStdout  bool
	composeForce   bool
	composeJSON    bool
	composeImport  bool
)

// composeFiles are the names Compose looks for, in its order.
var composeFiles = []string{"compose.yaml", "compose.yml", "docker-compose.yaml", "docker-compose.yml"}

func init() {
	migrateComposeCmd.Flags().StringVarP(&composeOutput, "output", "o", "main.pkl", "File to write")
	migrateComposeCmd.Flags().StringVarP(&composeProject, "project-name", "p", "", "Project name (default the file's name, else its directory)")
	migrateComposeCmd.Flags().BoolVar(&composeStdout, "stdout", false, "Print the configuration instead of writing it")
	migrateComposeCmd.Flags().BoolVar(&composeForce, "force", false, "Overwrite an existing output file")
	migrateComposeCmd.Flags().BoolVar(&composeJSON, "json", false, "Print the result as JSON")
	migrateComposeCmd.Flags().BoolVar(&composeImport, "import", false, "Add imports entries for the containers, networks, volumes and images that exist already, so apply adopts them")
	rootCmd.AddCommand(migrateComposeCmd)
}

// composeResult is migrate-from-compose's --json output.
type composeResult struct {
	Project    string   `json:"project"`
	Source     string   `json:"source"`
	Output     string   `json:"output,omitempty"`
	Containers []string `json:"containers"`
	Networks   []string `json:"networks"`
	Volumes    []string `json:"volumes"`
	Images     []string `json:"images"`
	Imports    []string `json:"imports"`
	Warnings   []string `json:"warnings"`
	Config     string   `json:"config,omitempty"`
}

func findComposeFile(args []string) (string, error) {
	if len(args) == 1 {
		return args[0], nil
	}
	for _, f := range composeFiles {
		if _, err := os.Stat(f); err == nil {
			return f, nil
		}
	}
	return "", fmt.Errorf("no compose file found (looked for %s)", strings.Join(composeFiles, ", "))
}

func runMigrateCompose(cmd *cobra.Command, args []string) error {
	src, err := findComposeFile(args)
	if err != nil {
		return err
	}
	env := map[string]string{}
	for _, kv := range os.Environ() {
		if k, v, ok := strings.Cut(kv, "="); ok {
			env[k] = v
		}
	}
	project, err := compose.LoadFile(src, compose.Options{Project: composeProject, Env: env})
	if err != nil {
		return err
	}
	if composeImport {
		if err := importExisting(cmd.Context(), project); err != nil {
			return err
		}
	}
	config := compose.Render(project, "picklr:/Config.pkl")

	res := composeResult{
		Project:    project.Name,
		Source:     src,
		Containers: names(project.Containers),
		Networks:   names(project.Networks),
		Volumes:    names(project.Volumes),
		Images:     names(project.Images),
		Imports:    project.ImportAddresses(),
		Warnings:   project.Warnings,
	}
	if res.Warnings == nil {
		res.Warnings = []string{}
	}
	out := cmd.OutOrStdout()
	if composeStdout {
		if composeJSON {
			res.Config = config
			return printJSON(res)
		}
		_, err := fmt.Fprint(out, config)
		return err
	}
	if _, err := os.Stat(composeOutput); err == nil && !composeForce {
		return fmt.Errorf("%s already exists; use --force to overwrite it, or --stdout", composeOutput)
	}
	if dir := filepath.Dir(composeOutput); dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	// The configuration can hold secrets from the environment.
	if err := state.WritePrivateFile(composeOutput, []byte(config)); err != nil {
		return fmt.Errorf("failed to write %s: %w", composeOutput, err)
	}
	res.Output = composeOutput
	if composeJSON {
		return printJSON(res)
	}
	fmt.Fprintf(out, "Wrote %s: %d containers, %d networks, %d volumes, %d images from %s.\n",
		composeOutput, len(res.Containers), len(res.Networks), len(res.Volumes), len(res.Images), src)
	if len(res.Warnings) > 0 {
		fmt.Fprintf(out, "\nNot converted (also listed at the top of %s):\n", composeOutput)
		for _, w := range res.Warnings {
			fmt.Fprintf(out, "  - %s\n", w)
		}
	}
	if len(res.Imports) > 0 {
		fmt.Fprintf(out, "\n%d existing resources will be imported by the first apply.\n", len(res.Imports))
	}
	fmt.Fprintln(out, "\nRun `picklr plan` to see what it would change.")
	return nil
}

func names(entries []compose.Named) []string {
	out := []string{}
	for _, e := range entries {
		out = append(out, e.Name)
	}
	return out
}

// importExisting asks the Docker daemon which of the project's resources
// exist and adds imports entries for them.
func importExisting(ctx context.Context, project *compose.Project) error {
	finder, err := docker.NewFinder()
	if err != nil {
		return err
	}
	defer finder.Close()
	var lookupErr error
	project.ImportExisting(func(typ, name string) bool {
		if lookupErr != nil {
			return false
		}
		ok, err := finder.Exists(ctx, typ, name)
		if err != nil {
			lookupErr = fmt.Errorf("checking for %s %s: %w", typ, name, err)
		}
		return ok
	})
	return lookupErr
}
