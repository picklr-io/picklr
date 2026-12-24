package cli

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/picklr-io/picklr/internal/eval"
	"github.com/spf13/cobra"
)

var (
	outputJSON bool
	outputRaw  bool
)

var outputCmd = &cobra.Command{
	Use:   "output [name]",
	Short: "Show output values from state",
	Long: `Reads output values from the state file.

If no name is given, all outputs are displayed. If a name is given,
only that output's value is printed.`,
	RunE: runOutput,
}

func init() {
	outputCmd.Flags().BoolVar(&outputJSON, "json", false, "Output in JSON format")
	outputCmd.Flags().BoolVar(&outputRaw, "raw", false, "Print a string, number or boolean output as-is, with no quotes or trailing newline, for scripts")
}

func runOutput(cmd *cobra.Command, args []string) error {
	wd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("failed to get working directory: %w", err)
	}

	evaluator := eval.NewEvaluator(wd)
	stateMgr, err := openState(cmd.Context(), wd, evaluator, nil)
	if err != nil {
		return err
	}

	s, err := stateMgr.Read(cmd.Context())
	if err != nil {
		return fmt.Errorf("failed to read state: %w", err)
	}

	if outputRaw && (outputJSON || len(args) == 0) {
		return fmt.Errorf("--raw needs an output name and can't be used with --json")
	}

	if len(args) > 0 {
		// Show specific output
		name := args[0]
		val, ok := s.Outputs[name]
		if !ok {
			return fmt.Errorf("output %q not found", name)
		}
		val = jsonFriendly(val)
		switch {
		case outputRaw:
			switch val.(type) {
			case string, bool, int, int64, float64:
				fmt.Print(val)
			default:
				return fmt.Errorf("output %q is not a string, number or boolean: use --json", name)
			}
		case outputJSON:
			data, err := json.Marshal(val)
			if err != nil {
				return fmt.Errorf("failed to marshal output %q: %w", name, err)
			}
			fmt.Println(string(data))
		default:
			if str, ok := val.(string); ok {
				fmt.Println(str)
				break
			}
			data, err := json.MarshalIndent(val, "", "  ")
			if err != nil {
				return fmt.Errorf("failed to marshal output %q: %w", name, err)
			}
			fmt.Println(string(data))
		}
		return nil
	}

	// Show all outputs
	if len(s.Outputs) == 0 {
		fmt.Println("No outputs defined.")
		return nil
	}

	// Sensitive values print only when asked for by name.
	outputs := maskValues(s.Outputs, s.SensitiveOutputs)
	if outputJSON {
		data, err := json.MarshalIndent(jsonFriendly(outputs), "", "  ")
		if err != nil {
			return fmt.Errorf("failed to marshal outputs: %w", err)
		}
		fmt.Println(string(data))
	} else {
		for _, k := range sortedKeys(outputs) {
			v := outputs[k]
			fmt.Printf("%s = %s\n", k, formatValue(v))
		}
	}

	return nil
}
