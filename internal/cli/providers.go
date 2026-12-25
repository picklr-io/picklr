package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/picklr-io/picklr/internal/engine"
	"github.com/picklr-io/picklr/internal/eval"
	"github.com/picklr-io/picklr/internal/ir"
	"github.com/picklr-io/picklr/internal/provider"
	"github.com/picklr-io/picklr/pkg/plugin"
	"github.com/spf13/cobra"
)

var providersJSON bool

var providersCmd = &cobra.Command{
	Use:   "providers [path]",
	Short: "List the providers the configuration and state use",
	Long: `Lists each provider the configuration uses or state records, with the
names of its settings (values aren't printed: they can hold credentials),
and the resource and data source types it manages, counted in the
configuration and in state.

Each provider is either compiled into Picklr or served by a plugin, a
picklr-provider-<name> executable found in .picklr/plugins, a
PICKLR_PLUGIN_PATH directory or PATH; the plugin's path is shown. A
provider with neither can't be planned or destroyed. A provider only in
state still has resources to destroy.`,
	Args: cobra.MaximumNArgs(1),
	RunE: runProviders,
}

func init() {
	providersCmd.Flags().BoolVar(&providersJSON, "json", false, "Print the providers as JSON")
}

// typeCounts counts resources and data sources by type.
type typeCounts struct {
	Resources map[string]int `json:"resources"`
	Data      map[string]int `json:"data"`
}

type providerUse struct {
	Name string `json:"name"`
	// Alias is the alias part of another configuration of a provider
	// ("west" for "aws.west").
	Alias string `json:"alias,omitempty"`
	// Builtin is false for a provider this Picklr doesn't have compiled in.
	Builtin bool `json:"builtin"`
	// Source is "builtin", "plugin" or "missing" (neither).
	Source string `json:"source"`
	// Plugin is the plugin executable serving the provider.
	Plugin string `json:"plugin,omitempty"`
	// Required is the configuration's requiredProviders entry for it.
	Required *ir.RequiredProvider `json:"required,omitempty"`
	Settings []string             `json:"settings"`
	Config   typeCounts           `json:"config"`
	State    typeCounts           `json:"state"`
}

func runProviders(cmd *cobra.Command, args []string) error {
	wd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("failed to get working directory: %w", err)
	}
	entryPoint := "main.pkl"
	if len(args) > 0 {
		abs, err := filepath.Abs(args[0])
		if err != nil {
			return err
		}
		info, err := os.Stat(abs)
		if err != nil {
			return err
		}
		if info.IsDir() {
			wd = abs
		} else {
			wd, entryPoint = filepath.Dir(abs), filepath.Base(abs)
		}
	}
	ctx := cmd.Context()
	evaluator := eval.NewEvaluator(wd)

	var cfg *ir.Config
	if _, err := os.Stat(filepath.Join(wd, entryPoint)); err == nil {
		if cfg, err = evaluator.LoadConfig(ctx, entryPoint, externalProps); err != nil {
			return fmt.Errorf("failed to load config: %w", err)
		}
	} else if len(args) > 0 || !errors.Is(err, os.ErrNotExist) {
		return err
	}

	var st *ir.State
	if cfg != nil || dirExists(filepath.Join(wd, picklrDir())) {
		backend, err := openState(ctx, wd, evaluator, cfg)
		if err != nil {
			return err
		}
		if st, err = backend.Read(ctx); err != nil {
			return fmt.Errorf("failed to read state: %w", err)
		}
	}

	uses := providerUses(cfg, st)
	locatePlugins(uses, wd)
	if providersJSON {
		return printJSON(map[string]any{"providers": uses})
	}
	renderProviders(cliOutput(), uses)
	return nil
}

// locatePlugins sets where each provider comes from: compiled in, a plugin
// found from the project directory wd, or missing.
func locatePlugins(uses []*providerUse, wd string) {
	reattach, _ := plugin.ReattachConfigs()
	for _, u := range uses {
		base := ir.BaseProvider(u.Name)
		r, attached := reattach[base]
		switch {
		case u.Builtin:
			u.Source = "builtin"
		case attached:
			u.Source = "plugin"
			u.Plugin = fmt.Sprintf("pid %d (%s)", r.Pid, plugin.ReattachEnv)
		default:
			u.Plugin = plugin.Discover(base, provider.PluginDirs(wd))
			u.Source = "plugin"
			if u.Plugin == "" {
				u.Source = "missing"
			}
		}
	}
}

func dirExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// providerUses gathers each provider the configuration or state uses.
func providerUses(cfg *ir.Config, st *ir.State) []*providerUse {
	byName := map[string]*providerUse{}
	use := func(name string) *providerUse {
		if name == "" {
			name = "null"
		}
		u, ok := byName[name]
		if !ok {
			_, alias, _ := strings.Cut(name, ".")
			u = &providerUse{
				Name:     name,
				Alias:    alias,
				Builtin:  slices.Contains(provider.Builtin(), ir.BaseProvider(name)),
				Settings: []string{},
				Config:   typeCounts{Resources: map[string]int{}, Data: map[string]int{}},
				State:    typeCounts{Resources: map[string]int{}, Data: map[string]int{}},
			}
			byName[name] = u
		}
		return u
	}
	settings := map[string]any{}
	if st != nil {
		for _, r := range st.Resources {
			use(r.Provider).State.Resources[r.Type]++
		}
		for _, d := range st.Data {
			use(d.Provider).State.Data[d.Type]++
		}
		for k, v := range st.Providers {
			settings[k] = v
		}
	}
	if cfg != nil {
		for _, r := range engine.ExpandForEach(cfg.Resources) {
			use(r.Provider).Config.Resources[r.Type]++
		}
		for _, d := range cfg.Data {
			use(d.Provider).Config.Data[d.Type]++
		}
		for name, req := range cfg.RequiredProviders {
			use(name).Required = req
		}
		// The configuration's settings are the ones the next plan uses.
		if cfg.Providers != nil {
			settings = cfg.Providers
		}
	}
	for name, s := range settings {
		m, ok := s.(map[string]any)
		if !ok {
			continue
		}
		u := use(name)
		for k, v := range m {
			if v != nil {
				u.Settings = append(u.Settings, k)
			}
		}
		sort.Strings(u.Settings)
	}
	uses := make([]*providerUse, 0, len(byName))
	for _, u := range byName {
		// An alias of a plugin is installed with the plugin.
		if u.Alias != "" && u.Required == nil && cfg != nil {
			u.Required = cfg.RequiredProviders[ir.BaseProvider(u.Name)]
		}
		uses = append(uses, u)
	}
	sort.Slice(uses, func(i, j int) bool { return uses[i].Name < uses[j].Name })
	return uses
}

func renderProviders(w io.Writer, uses []*providerUse) {
	if len(uses) == 0 {
		fmt.Fprintln(w, "No providers: the configuration and state have no resources.")
		return
	}
	for i, u := range uses {
		if i > 0 {
			fmt.Fprintln(w)
		}
		name := u.Name
		if u.Alias != "" {
			name += " (alias of " + ir.BaseProvider(u.Name) + ")"
		}
		switch u.Source {
		case "plugin":
			name += " (plugin: " + u.Plugin + ")"
		case "missing":
			if u.Required != nil {
				name += " (not installed: run 'picklr providers install')"
			} else {
				name += fmt.Sprintf(" (not available: not compiled in, and no %s plugin found)", plugin.ExecutableName(ir.BaseProvider(u.Name)))
			}
		}
		fmt.Fprintln(w, name)
		if u.Required != nil {
			fmt.Fprintf(w, "  source: %s\n", u.Required.Source)
		}
		if len(u.Settings) > 0 {
			fmt.Fprintf(w, "  settings: %s\n", strings.Join(u.Settings, ", "))
		}
		writeCounts(w, "configuration", u.Config.Resources)
		writeCounts(w, "configuration data", u.Config.Data)
		writeCounts(w, "state", u.State.Resources)
		writeCounts(w, "state data", u.State.Data)
	}
}

func writeCounts(w io.Writer, label string, counts map[string]int) {
	if len(counts) == 0 {
		return
	}
	types := make([]string, 0, len(counts))
	for t := range counts {
		types = append(types, t)
	}
	sort.Strings(types)
	parts := make([]string, len(types))
	for i, t := range types {
		parts[i] = fmt.Sprintf("%s (%d)", t, counts[t])
	}
	fmt.Fprintf(w, "  %s: %s\n", label, strings.Join(parts, ", "))
}
