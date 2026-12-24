package cli

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/picklr-io/picklr/internal/eval"
	"github.com/picklr-io/picklr/internal/ir"
	"github.com/picklr-io/picklr/internal/state"
	"github.com/spf13/cobra"
)

var initCmd = &cobra.Command{
	Use:   "init",
	Short: "Initialize a new Picklr project",
	Long:  `Creates a new Picklr project with default configuration files.`,
	RunE:  runInit,
}

func runInit(cmd *cobra.Command, args []string) error {
	// Create .picklr directory
	if err := os.MkdirAll(".picklr", 0755); err != nil {
		return fmt.Errorf("failed to create .picklr directory: %w", err)
	}

	// Create main.pkl if it doesn't exist
	mainPkl := "main.pkl"
	if _, err := os.Stat(mainPkl); os.IsNotExist(err) {
		content := `// Picklr configuration
// See: https://github.com/picklr-io/picklr

amends "picklr:/Config.pkl"

// Import resource schemas from the schemas bundled with picklr, e.g.:
// import "picklr:/aws/S3.pkl"
// import "picklr:/null/Resource.pkl"

// Provider blocks group typed resources, e.g.:
// aws {
//   region = "us-east-1"
//   buckets { new S3.Bucket { name = "logs"; bucket = "my-logs-bucket" } }
// }

// Resources that don't belong to a provider block can be listed directly.
resources {}

outputs {}
`
		if err := os.WriteFile(mainPkl, []byte(content), 0644); err != nil {
			return fmt.Errorf("failed to create %s: %w", mainPkl, err)
		}
		fmt.Printf("Created %s\n", mainPkl)
	}

	// Create empty state file with UUID lineage
	statePath := filepath.Join(".picklr", "state.pkl")
	if _, err := os.Stat(statePath); os.IsNotExist(err) {
		content := state.SerializeState(&ir.State{Version: 1, Lineage: state.NewLineage()})
		if err := state.WritePrivateFile(statePath, []byte(content)); err != nil {
			return fmt.Errorf("failed to create state file: %w", err)
		}
		fmt.Printf("Created %s\n", statePath)
	}

	// Keep what mustn't be committed out of git; state itself can be.
	ignorePath := filepath.Join(".picklr", ".gitignore")
	if _, err := os.Stat(ignorePath); os.IsNotExist(err) {
		if err := os.WriteFile(ignorePath, []byte(picklrGitignore), 0o644); err != nil {
			return fmt.Errorf("failed to create %s: %w", ignorePath, err)
		}
		fmt.Printf("Created %s\n", ignorePath)
	}

	// Install the provider plugins the configuration requires.
	wd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("failed to get working directory: %w", err)
	}
	required, err := eval.NewEvaluator(wd).LoadRequiredProviders(cmd.Context(), mainPkl, externalProps)
	if err != nil {
		return err
	}
	if len(required) > 0 {
		if _, err := installProviders(cmd.Context(), wd, required, slices.Sorted(maps.Keys(required)), false, os.Stdout); err != nil {
			return err
		}
	}

	fmt.Println("\nPicklr initialized successfully!")
	fmt.Println("Next steps:")
	fmt.Println("  1. Edit main.pkl to define your infrastructure")
	fmt.Println("  2. Run 'picklr plan' to see what will be created")
	fmt.Println("  3. Run 'picklr apply' to create your infrastructure")

	return nil
}

// picklrGitignore is the .picklr/.gitignore init writes. State files and
// providers.lock stay committable; backups hold old secrets, plugins are
// binaries for one platform, and the rest is local to a machine.
const picklrGitignore = `# Written by picklr init. state*.pkl and providers.lock can be committed.
# Earlier states, which can hold secrets that were since rotated.
backups/
# Provider plugin binaries: run "picklr providers install" instead.
plugins/
# Local history of state changes.
audit.log
# Lock files and interrupted writes.
*.pkl.lock
.*.tmp-*
`
