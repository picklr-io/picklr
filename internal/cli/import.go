package cli

import (
	"fmt"
	"os"

	"github.com/picklr-io/picklr/internal/engine"
	"github.com/picklr-io/picklr/internal/eval"
	"github.com/picklr-io/picklr/internal/ir"
	"github.com/picklr-io/picklr/internal/provider"
	"github.com/spf13/cobra"
)

var importCmd = &cobra.Command{
	Use:   "import <resource-address> <cloud-id>",
	Short: "Import existing infrastructure into Picklr state",
	Long: `Import an existing resource into the Picklr state file.

Declare the resource in main.pkl first: import records its configured
settings, with the live values the provider can read, so the next plan
changes only what differs instead of replacing the resource.

Example:
  picklr import aws:S3.Bucket.my-bucket my-bucket-name`,
	Args: cobra.ExactArgs(2),
	RunE: runImport,
}

// importDryRun makes import check the resource and print what it would
// record, without writing state or taking the lock.
var importDryRun bool

func init() {
	importCmd.Flags().BoolVar(&importDryRun, "dry-run", false, "Check the resource exists and print what would be recorded, without writing state")
}

func runImport(cmd *cobra.Command, args []string) error {
	addr, cloudID := args[0], args[1]
	if _, _, err := ir.ParseAddress(addr); err != nil {
		return err
	}

	wd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("failed to get working directory: %w", err)
	}
	ctx := cmd.Context()
	evaluator := eval.NewEvaluator(wd)
	cfg, err := evaluator.LoadConfig(ctx, "main.pkl", externalProps)
	if err != nil {
		return fmt.Errorf("failed to load config: %w", err)
	}
	res, err := engine.ConfiguredResource(cfg, addr)
	if err != nil {
		return err
	}

	stateMgr, err := openState(ctx, wd, evaluator, cfg)
	if err != nil {
		return err
	}
	if !importDryRun {
		unlock, err := lockState(cmd.Context(), stateMgr)
		if err != nil {
			return err
		}
		defer unlock()
	}
	currentState, err := stateMgr.Read(ctx)
	if err != nil {
		return fmt.Errorf("failed to read state: %w", err)
	}
	for _, r := range currentState.Resources {
		if r.Address() == addr {
			return fmt.Errorf("resource %s already exists in state", addr)
		}
	}

	registry := provider.NewRegistry()
	if err := registry.LoadProvider(res.Provider); err != nil {
		return fmt.Errorf("failed to load provider %s: %w", res.Provider, err)
	}
	if err := registry.Configure(ctx, engine.ProviderSettings(cfg, currentState)); err != nil {
		return err
	}

	fmt.Printf("Importing %s (id: %s)...\n", addr, cloudID)
	imported, err := engine.NewEngine(registry).ImportResource(ctx, res, cloudID)
	if err != nil {
		return err
	}
	if importDryRun {
		fmt.Println("\nWould record:")
		printStateResource(imported, false)
		fmt.Println("\nDry run: state not changed.")
		return nil
	}
	currentState.Resources = append(currentState.Resources, imported)
	currentState.Serial++
	if err := stateMgr.Write(ctx, currentState); err != nil {
		return fmt.Errorf("failed to write state: %w", err)
	}

	fmt.Printf("Successfully imported %s\n", addr)
	fmt.Println("Run \"picklr plan\" to see how it differs from the configuration.")
	return nil
}
