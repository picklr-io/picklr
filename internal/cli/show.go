package cli

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/picklr-io/picklr/internal/eval"
	"github.com/picklr-io/picklr/internal/ir"
	"github.com/spf13/cobra"
)

var (
	showJSON     bool
	showMarkdown bool
)

var showCmd = &cobra.Command{
	Use:   "show [plan-file]",
	Short: "Show the current state or a saved plan",
	Long: `Displays a human-readable view of the current state file, or, given a
plan file saved with "plan -o", the changes that plan will make.`,
	Args: cobra.MaximumNArgs(1),
	RunE: runShow,
}

func init() {
	showCmd.Flags().BoolVar(&showJSON, "json", false, "Output in JSON format")
	showCmd.Flags().BoolVar(&showMarkdown, "markdown", false, "Print a saved plan as Markdown, e.g. for a pull request comment")
}

func runShow(cmd *cobra.Command, args []string) error {
	if showJSON && showMarkdown {
		return fmt.Errorf("--json and --markdown can't be used together")
	}
	if showMarkdown && len(args) == 0 {
		return fmt.Errorf("--markdown shows a saved plan: picklr show <plan-file> --markdown")
	}
	if len(args) == 1 {
		return showPlanFile(args[0])
	}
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
		data, err := marshalVersioned(maskedState(s))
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

// showPlanFile renders a plan saved with "plan -o" as plan printed it.
func showPlanFile(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("failed to read plan file: %w", err)
	}
	if data, err = decodePlanFile(path, data); err != nil {
		return err
	}
	var plan ir.Plan
	if err := json.Unmarshal(data, &plan); err != nil || plan.Summary == nil {
		return fmt.Errorf("%s is not a saved plan (save one with: picklr plan -o %s)", path, path)
	}
	if showJSON {
		return renderPlanJSON(&plan, cliOutput())
	}
	if showMarkdown {
		if err := renderPlanMarkdown(&plan, cliOutput()); err != nil {
			return err
		}
		if m := plan.Metadata; m != nil {
			fmt.Fprintf(cliOutput(), "\n<sub>Saved plan, created %s against %s.</sub>\n", m.Timestamp, savedAgainst(m))
		}
		return nil
	}
	if m := plan.Metadata; m != nil {
		fmt.Printf("Saved plan: created %s against %s\n", m.Timestamp, savedAgainst(m))
	}
	if plan.HasChanges() {
		fmt.Println("\nPicklr will perform the following actions:")
		renderPlanChanges(&plan)
	} else {
		fmt.Println("\nNo changes. Infrastructure is up-to-date.")
	}
	renderPlanSummary(&plan)
	return nil
}

// savedAgainst describes the state a saved plan was made against.
func savedAgainst(m *ir.PlanMetadata) string {
	if m.StateSerial == nil {
		return "an unrecorded state serial"
	}
	return fmt.Sprintf("state serial %d", *m.StateSerial)
}
