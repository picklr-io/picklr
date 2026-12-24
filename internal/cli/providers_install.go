package cli

import (
	"context"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/picklr-io/picklr/internal/eval"
	"github.com/picklr-io/picklr/internal/ir"
	"github.com/picklr-io/picklr/internal/provider"
	"github.com/spf13/cobra"
)

var (
	providersInstallUpgrade bool
	providersInstallJSON    bool
)

var providersInstallCmd = &cobra.Command{
	Use:   "install [provider...]",
	Short: "Install the provider plugins the configuration requires",
	Long: `Downloads each provider plugin main.pkl names in requiredProviders into
.picklr/plugins, checks it against the configured SHA-256 for this platform,
and records it in .picklr/providers.lock. A plugin that is already installed
is kept (and checked against the lock file); --upgrade downloads it again.

With arguments, only those providers are installed.`,
	RunE: runProvidersInstall,
}

func init() {
	providersCmd.AddCommand(providersInstallCmd)
	providersInstallCmd.Flags().BoolVar(&providersInstallUpgrade, "upgrade", false, "Download plugins again even when installed")
	providersInstallCmd.Flags().BoolVar(&providersInstallJSON, "json", false, "Print the result as JSON")
}

func runProvidersInstall(cmd *cobra.Command, args []string) error {
	wd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("failed to get working directory: %w", err)
	}
	ctx := cmd.Context()
	required, err := eval.NewEvaluator(wd).LoadRequiredProviders(ctx, "main.pkl", externalProps)
	if err != nil {
		return err
	}
	names := args
	if len(names) == 0 {
		names = slices.Sorted(maps.Keys(required))
	}
	for _, name := range names {
		if _, ok := required[name]; !ok {
			return fmt.Errorf("main.pkl has no requiredProviders entry for %s", name)
		}
	}
	out := io.Writer(cliOutput())
	if providersInstallJSON {
		out = io.Discard
	}
	results, err := installProviders(ctx, wd, required, names, providersInstallUpgrade, out)
	if providersInstallJSON {
		if results == nil {
			results = []*provider.InstallResult{}
		}
		if jerr := printJSON(map[string]any{"providers": results}); jerr != nil {
			return jerr
		}
	}
	return err
}

// installProviders installs the named required providers, reporting each
// to w, and stops at the first failure.
func installProviders(ctx context.Context, wd string, required map[string]*ir.RequiredProvider, names []string, upgrade bool, w io.Writer) ([]*provider.InstallResult, error) {
	if len(names) == 0 {
		fmt.Fprintln(w, "No provider plugins to install: main.pkl has no requiredProviders.")
		return nil, nil
	}
	var results []*provider.InstallResult
	for _, name := range names {
		res, err := provider.Install(ctx, wd, name, required[name], upgrade)
		if err != nil {
			return results, err
		}
		results = append(results, res)
		switch {
		case !res.Installed:
			fmt.Fprintf(w, "%s: already installed (%s)\n", name, res.Path)
		case res.Verified:
			fmt.Fprintf(w, "%s: installed from %s (checksum verified)\n", name, res.Source)
		default:
			fmt.Fprintf(w, "%s: installed from %s\n", name, res.Source)
			fmt.Fprintf(w, "  requiredProviders has no checksum for %s; add [\"%s\"] = \"%s\" to trust only this download\n",
				provider.Platform(), provider.Platform(), res.DownloadSHA256)
		}
	}
	installed := 0
	for _, r := range results {
		if r.Installed {
			installed++
		}
	}
	if installed > 0 {
		fmt.Fprintf(w, "Installed %d provider plugin(s) and recorded them in %s.\n", installed, provider.LockFile)
	}
	return results, nil
}

var (
	requiredOnce  sync.Once
	requiredNames map[string]*ir.RequiredProvider
)

// requiredByConfig reports whether main.pkl in the current directory lists
// provider name in requiredProviders. It reads them once per command, and
// treats a configuration it can't read as listing none.
func requiredByConfig(name string) bool {
	requiredOnce.Do(func() {
		wd, err := os.Getwd()
		if err != nil {
			return
		}
		if _, err := os.Stat(filepath.Join(wd, "main.pkl")); err != nil {
			return
		}
		requiredNames, _ = eval.NewEvaluator(wd).LoadRequiredProviders(context.Background(), "main.pkl", externalProps)
	})
	_, ok := requiredNames[name]
	return ok
}
