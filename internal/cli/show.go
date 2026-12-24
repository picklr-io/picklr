package cli

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/picklr-io/picklr/internal/eval"
	"github.com/spf13/cobra"
)

var (
	showJSON bool
)

var showCmd = &cobra.Command{
	Use:   "show",
	Short: "Show the current state",
	Long:  `Displays a human-readable view of the current state file.`,
	RunE:  runShow,
}

func init() {
	showCmd.Flags().BoolVar(&showJSON, "json", false, "Output in JSON format")
}

func runShow(cmd *cobra.Command, args []string) error {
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

	if showJSON {
		data, err := json.MarshalIndent(maskedState(s), "", "  ")
		if err != nil {
			return fmt.Errorf("failed to marshal state: %w", err)
		}
		fmt.Println(string(data))
		return nil
	}

	fmt.Printf("State: version=%d serial=%d lineage=%s\n", s.Version, s.Serial, s.Lineage)
	fmt.Printf("Resources: %d\n", len(s.Resources))
	if len(s.Data) > 0 {
		fmt.Printf("Data sources: %d\n", len(s.Data))
	}
	fmt.Println()

	for _, res := range s.Resources {
		addr := fmt.Sprintf("%s.%s", res.Type, res.Name)
		fmt.Printf("# %s\n", addr)
		fmt.Printf("  provider = %s\n", res.Provider)

		if len(res.Outputs) > 0 {
			outputs := maskValues(res.Outputs, res.Sensitive)
			for _, k := range sortedKeys(outputs) {
				v := outputs[k]
				fmt.Printf("  %s = %s\n", k, formatValue(v))
			}
		}
		fmt.Println()
	}

	for _, d := range s.Data {
		fmt.Printf("# %s (data source)\n", d.Address())
		fmt.Printf("  provider = %s\n", d.Provider)
		outputs := maskValues(d.Outputs, d.Sensitive)
		for _, k := range sortedKeys(outputs) {
			fmt.Printf("  %s = %s\n", k, formatValue(outputs[k]))
		}
		fmt.Println()
	}

	if len(s.Outputs) > 0 {
		fmt.Println("Outputs:")
		outputs := maskValues(s.Outputs, s.SensitiveOutputs)
		for _, k := range sortedKeys(outputs) {
			v := outputs[k]
			fmt.Printf("  %s = %s\n", k, formatValue(v))
		}
	}

	return nil
}
