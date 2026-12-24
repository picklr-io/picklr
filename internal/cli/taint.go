package cli

import (
	"fmt"
	"os"

	"github.com/picklr-io/picklr/internal/eval"
	"github.com/picklr-io/picklr/internal/ir"
	"github.com/spf13/cobra"
)

var taintCmd = &cobra.Command{
	Use:   "taint <address>...",
	Short: "Mark resources for recreation",
	Long: `Marks resources as tainted, forcing them to be destroyed and recreated
on the next apply.

Each argument is an address, a resource type or a glob pattern
(e.g. 'aws:EC2.Instance.web-*'). Every argument must match a resource in
state, or nothing is changed.`,
	Args: cobra.MinimumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error { return setTaint(cmd, args, true) },
}

var untaintCmd = &cobra.Command{
	Use:   "untaint <address>...",
	Short: "Remove taint from resources",
	Long: `Removes the taint mark from resources, preventing forced recreation.

Arguments are addresses, types or patterns, as for taint.`,
	Args: cobra.MinimumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error { return setTaint(cmd, args, false) },
}

// taintDryRun makes taint and untaint print what they would change without
// writing state.
var taintDryRun bool

func init() {
	taintCmd.Flags().BoolVar(&taintDryRun, "dry-run", false, "Print what would change without writing state")
	untaintCmd.Flags().BoolVar(&taintDryRun, "dry-run", false, "Print what would change without writing state")
}

// taintSelection returns the resources in s that the patterns select. Every
// pattern must select at least one resource; a pattern that only names data
// sources gets its own error, since data sources are read on every plan.
func taintSelection(s *ir.State, patterns []string) ([]*ir.ResourceState, error) {
	var selected []*ir.ResourceState
	seen := make(map[*ir.ResourceState]bool)
	for _, p := range patterns {
		matched := false
		for _, res := range s.Resources {
			if ir.MatchAddress(p, res.Type, res.Name) {
				matched = true
				if !seen[res] {
					seen[res] = true
					selected = append(selected, res)
				}
			}
		}
		if matched {
			continue
		}
		for _, d := range s.Data {
			if ir.MatchAddress(p, d.Type, d.Name) {
				return nil, fmt.Errorf("%s is a data source, which can't be tainted: every plan reads it again", p)
			}
		}
		return nil, fmt.Errorf("resource %s not found in state", p)
	}
	return selected, nil
}

func setTaint(cmd *cobra.Command, args []string, taint bool) error {
	wd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("failed to get working directory: %w", err)
	}

	ctx := cmd.Context()
	evaluator := eval.NewEvaluator(wd)
	stateMgr, err := openState(ctx, wd, evaluator, nil)
	if err != nil {
		return err
	}

	if !taintDryRun {
		unlock, err := lockState(cmd.Context(), stateMgr)
		if err != nil {
			return err
		}
		defer unlock()
	}

	s, err := stateMgr.Read(ctx)
	if err != nil {
		return fmt.Errorf("failed to read state: %w", err)
	}

	selected, err := taintSelection(s, args)
	if err != nil {
		return err
	}

	for _, res := range selected {
		if taint {
			if res.Outputs == nil {
				res.Outputs = make(map[string]any)
			}
			res.Outputs["_tainted"] = true
		} else if res.Outputs != nil {
			delete(res.Outputs, "_tainted")
		}
	}

	if !taintDryRun {
		s.Serial++
		if err := stateMgr.Write(ctx, s); err != nil {
			return fmt.Errorf("failed to write state: %w", err)
		}
	}

	for _, res := range selected {
		addr := res.Address()
		switch {
		case taint && taintDryRun:
			fmt.Printf("Would taint %s\n", addr)
		case taint:
			fmt.Printf("Resource %s has been tainted. It will be recreated on next apply.\n", addr)
		case taintDryRun:
			fmt.Printf("Would untaint %s\n", addr)
		default:
			fmt.Printf("Resource %s has been untainted.\n", addr)
		}
	}
	if taintDryRun {
		fmt.Println("Dry run: state not changed.")
	}
	return nil
}
