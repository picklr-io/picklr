package cli

import (
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"

	"github.com/picklr-io/picklr/internal/provider"
	"github.com/picklr-io/picklr/pkg/schemas"
	"github.com/spf13/cobra"
)

var providersSchemaModule string

var providersSchemaCmd = &cobra.Command{
	Use:   "schema <provider>",
	Short: "Print a provider's Pkl schema",
	Long: `Prints the Pkl schema a provider plugin serves (what
'import "picklr:/plugins/<provider>.pkl"' loads). For a compiled-in
provider, lists its schema modules under picklr:/<provider>/; --module
prints one of them.`,
	Args: cobra.ExactArgs(1),
	RunE: runProvidersSchema,
}

func init() {
	providersCmd.AddCommand(providersSchemaCmd)
	providersSchemaCmd.Flags().StringVar(&providersSchemaModule, "module", "", "Print this schema module of a compiled-in provider (e.g. S3 or S3.pkl)")
}

func runProvidersSchema(cmd *cobra.Command, args []string) error {
	name := args[0]
	out := cliOutput()
	if !slices.Contains(provider.Builtin(), name) {
		if providersSchemaModule != "" {
			return fmt.Errorf("--module is for compiled-in providers; plugin %s serves one schema", name)
		}
		text, err := provider.PluginSchema(name)
		if err != nil {
			return err
		}
		if strings.TrimSpace(text) == "" {
			return fmt.Errorf("provider plugin %s serves no schema", name)
		}
		fmt.Fprint(out, text)
		if !strings.HasSuffix(text, "\n") {
			fmt.Fprintln(out)
		}
		return nil
	}

	modules, err := fs.Glob(schemas.FS, name+"/*.pkl")
	if err != nil {
		return err
	}
	if providersSchemaModule != "" {
		file := strings.TrimSuffix(providersSchemaModule, ".pkl") + ".pkl"
		data, err := fs.ReadFile(schemas.FS, path.Join(name, file))
		if err != nil {
			var names []string
			for _, m := range modules {
				names = append(names, strings.TrimSuffix(path.Base(m), ".pkl"))
			}
			return fmt.Errorf("provider %s has no schema module %s (it has %s)", name, file, strings.Join(names, ", "))
		}
		_, err = out.Write(data)
		return err
	}
	for _, m := range modules {
		fmt.Fprintf(out, "%s:/%s\n", schemas.Scheme, m)
	}
	return nil
}
