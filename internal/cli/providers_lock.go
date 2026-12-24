package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/picklr-io/picklr/internal/eval"
	"github.com/picklr-io/picklr/internal/ir"
	"github.com/picklr-io/picklr/internal/provider"
	"github.com/picklr-io/picklr/pkg/plugin"
	"github.com/spf13/cobra"
)

var providersLockCmd = &cobra.Command{
	Use:   "lock [provider...]",
	Short: "Record the checksums of provider plugins",
	Long: `Records the SHA-256 of each provider plugin in .picklr/providers.lock,
replacing what was recorded. Picklr records a plugin the first time it is
used and refuses one whose checksum no longer matches; run this after
installing a plugin version you trust.

With no arguments, every plugin the configuration and state use is
recorded.`,
	RunE: runProvidersLock,
}

func init() {
	providersCmd.AddCommand(providersLockCmd)
}

func runProvidersLock(cmd *cobra.Command, args []string) error {
	wd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("failed to get working directory: %w", err)
	}
	names := args
	if len(names) == 0 {
		if names, err = usedPlugins(cmd, wd); err != nil {
			return err
		}
		if len(names) == 0 {
			fmt.Println("No provider plugins: every provider the configuration and state use is compiled in.")
			return nil
		}
	}

	lock, err := provider.ReadLock(wd)
	if err != nil {
		return err
	}
	for _, name := range names {
		if slices.Contains(provider.Builtin(), name) {
			return fmt.Errorf("provider %s is compiled in; only plugins are locked", name)
		}
		path := plugin.Discover(name, provider.PluginDirs(wd))
		if path == "" {
			return fmt.Errorf("no %s plugin found for provider %s", plugin.ExecutableName(name), name)
		}
		sum, err := provider.FileSHA256(path)
		if err != nil {
			return err
		}
		lock.Providers[name] = provider.LockedPlugin{SHA256: sum, Path: path}
		fmt.Printf("%s: %s (%s)\n", name, sum, path)
	}
	if err := provider.WriteLock(wd, lock); err != nil {
		return err
	}
	fmt.Printf("Recorded %d provider plugin(s) in %s.\n", len(names), provider.LockFile)
	return nil
}

// usedPlugins names the providers the configuration in wd and its state use
// that aren't compiled in.
func usedPlugins(cmd *cobra.Command, wd string) ([]string, error) {
	ctx := cmd.Context()
	evaluator := eval.NewEvaluator(wd)
	var cfg *ir.Config
	if _, err := os.Stat(filepath.Join(wd, "main.pkl")); err == nil {
		if cfg, err = evaluator.LoadConfig(ctx, "main.pkl", externalProps); err != nil {
			return nil, fmt.Errorf("failed to load config: %w", err)
		}
	}
	var st *ir.State
	if cfg != nil || dirExists(filepath.Join(wd, picklrDir())) {
		backend, err := openState(ctx, wd, evaluator, cfg)
		if err != nil {
			return nil, err
		}
		if st, err = backend.Read(ctx); err != nil {
			return nil, fmt.Errorf("failed to read state: %w", err)
		}
	}
	var names []string
	for _, u := range providerUses(cfg, st) {
		if !u.Builtin {
			names = append(names, u.Name)
		}
	}
	return names, nil
}
