package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/picklr-io/picklr/internal/engine"
	"github.com/picklr-io/picklr/internal/eval"
	"github.com/picklr-io/picklr/internal/ir"
	"github.com/picklr-io/picklr/internal/provider"
	"github.com/picklr-io/picklr/internal/state"
)

var testCmd = &cobra.Command{
	Use:   "test [path...]",
	Short: "Run a configuration's tests",
	Long: `Runs test files: Pkl modules amending picklr:/Test.pkl, by default every
.pkl file in tests/. Each run plans the configuration under test (by default
../main.pkl from the test file) with its own external properties against an
empty state, and checks the planned actions, output values and check results
it expects. The configuration's own state is never read or written.

The command exits 1 when any expectation fails.`,
	RunE: runTest,
}

// testResult is the outcome of one run.
type testResult struct {
	File     string   `json:"file"`
	Run      string   `json:"run"`
	Passed   bool     `json:"passed"`
	Failures []string `json:"failures,omitempty"`
}

func runTest(cmd *cobra.Command, args []string) error {
	wd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("failed to get working directory: %w", err)
	}
	files, err := testFiles(wd, args)
	if err != nil {
		return err
	}
	ctx := cmd.Context()

	var results []testResult
	for _, file := range files {
		rel, err := filepath.Rel(wd, file)
		if err != nil {
			rel = file
		}
		tf, err := eval.NewEvaluator(filepath.Dir(file)).LoadTest(ctx, file)
		if err != nil {
			r := testResult{File: rel, Run: "(load)", Failures: []string{err.Error()}}
			results = append(results, r)
			printTestResult(r)
			continue
		}
		configPath := filepath.Join(filepath.Dir(file), filepath.FromSlash(tf.Configuration))
		for _, run := range tf.Runs {
			r := testResult{File: rel, Run: run.Name, Failures: runTestRun(ctx, configPath, run)}
			r.Passed = len(r.Failures) == 0
			results = append(results, r)
			printTestResult(r)
		}
	}

	passed := 0
	for _, r := range results {
		if r.Passed {
			passed++
		}
	}
	fmt.Printf("\n%d passed, %d failed\n", passed, len(results)-passed)
	if passed < len(results) {
		return fmt.Errorf("%d of %d test run(s) failed", len(results)-passed, len(results))
	}
	return nil
}

// testFiles returns the test files args name (files, or directories whose
// .pkl files are tests), by default the tests directory in wd.
func testFiles(wd string, args []string) ([]string, error) {
	if len(args) == 0 {
		dir := filepath.Join(wd, "tests")
		if _, err := os.Stat(dir); err != nil {
			return nil, fmt.Errorf("no tests: put test files (amending \"picklr:/Test.pkl\") in %s, or name them", dir)
		}
		args = []string{dir}
	}
	var files []string
	for _, arg := range args {
		path, err := filepath.Abs(arg)
		if err != nil {
			return nil, err
		}
		info, err := os.Stat(path)
		if err != nil {
			return nil, fmt.Errorf("failed to stat %s: %w", arg, err)
		}
		if !info.IsDir() {
			files = append(files, path)
			continue
		}
		matches, err := filepath.Glob(filepath.Join(path, "*.pkl"))
		if err != nil {
			return nil, err
		}
		sort.Strings(matches)
		files = append(files, matches...)
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("no test files found in %s", strings.Join(args, ", "))
	}
	return files, nil
}

// runTestRun plans the configuration at configPath as run says and
// returns each expectation that failed.
func runTestRun(ctx context.Context, configPath string, run *ir.TestRun) []string {
	props := map[string]string{}
	for k, v := range externalProps {
		props[k] = v
	}
	for k, v := range run.Props {
		props[k] = v
	}

	cfg, plan, err := planTestRun(ctx, configPath, props)
	if run.ExpectError != nil {
		switch {
		case err == nil:
			return []string{fmt.Sprintf("expected an error containing %q, but the plan succeeded", *run.ExpectError)}
		case !strings.Contains(err.Error(), *run.ExpectError):
			return []string{fmt.Sprintf("expected an error containing %q, got: %v", *run.ExpectError, err)}
		}
		return nil
	}
	if err != nil {
		return []string{err.Error()}
	}
	if run.Expect == nil {
		return nil
	}
	return checkTestExpect(run.Expect, cfg, plan)
}

// planTestRun plans the configuration against an empty state.
func planTestRun(ctx context.Context, configPath string, props map[string]string) (*ir.Config, *ir.Plan, error) {
	dir := filepath.Dir(configPath)
	evaluator := eval.NewEvaluator(dir)
	cfg, err := evaluator.LoadConfig(ctx, filepath.Base(configPath), props)
	if err != nil {
		return nil, nil, err
	}
	if err := engine.ValidateConfig(cfg); err != nil {
		return nil, nil, err
	}
	registry := provider.NewRegistry()
	if err := loadRequiredProviders(registry, cfg); err != nil {
		return nil, nil, err
	}
	eng := engine.NewEngine(registry)
	eng.RemoteState = remoteStateReader(dir, evaluator)
	plan, err := eng.CreatePlan(ctx, cfg, &ir.State{Version: 1, Lineage: state.NewLineage()})
	if err != nil {
		return nil, nil, err
	}
	return cfg, plan, nil
}

// checkTestExpect compares a plan with what a run expects.
func checkTestExpect(expect *ir.TestExpect, cfg *ir.Config, plan *ir.Plan) []string {
	var failures []string

	actions := map[string]string{}
	for _, r := range engine.ExpandForEach(cfg.Resources) {
		actions[r.Type+"."+r.Name] = "NOOP"
	}
	for _, d := range cfg.Data {
		actions[d.Type+"."+d.Name] = "NOOP"
	}
	for _, c := range plan.Changes {
		actions[c.Address] = c.Action
	}
	for _, addr := range sortedKeys(expect.Actions) {
		want := expect.Actions[addr]
		got, ok := actions[addr]
		switch {
		case !ok:
			failures = append(failures, fmt.Sprintf("%s: expected %s, but the configuration has no such resource", addr, want))
		case got != want:
			failures = append(failures, fmt.Sprintf("%s: expected %s, got %s", addr, want, got))
		}
	}

	outputs := map[string]any{}
	for k, v := range plan.Outputs {
		outputs[k] = v
	}
	for _, oc := range plan.OutputChanges {
		if oc.Action != "delete" {
			outputs[oc.Name] = oc.After
		}
	}
	for _, name := range sortedKeys(expect.Outputs) {
		want := expect.Outputs[name]
		got, ok := outputs[name]
		switch {
		case !ok:
			failures = append(failures, fmt.Sprintf("output %s: expected %s, but there is no such output", name, testValue(want)))
		case !sameTestValue(want, got):
			failures = append(failures, fmt.Sprintf("output %s: expected %s, got %s", name, testValue(want), testValue(got)))
		}
	}

	checks := map[string]string{}
	for _, r := range plan.CheckResults {
		checks[r.Name] = r.Status
	}
	for _, name := range sortedKeys(expect.Checks) {
		want := expect.Checks[name]
		got, ok := checks[name]
		switch {
		case !ok:
			failures = append(failures, fmt.Sprintf("check %s: expected %s, but there is no such check", name, want))
		case got != want:
			failures = append(failures, fmt.Sprintf("check %s: expected %s, got %s", name, want, got))
		}
	}
	return failures
}

// sameTestValue compares values as JSON, so 1 and 1.0 are the same.
func sameTestValue(a, b any) bool {
	return reflect.DeepEqual(jsonValue(a), jsonValue(b))
}

func jsonValue(v any) any {
	data, err := json.Marshal(v)
	if err != nil {
		return v
	}
	var out any
	if err := json.Unmarshal(data, &out); err != nil {
		return v
	}
	return out
}

func testValue(v any) string {
	data, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(data)
}

func printTestResult(r testResult) {
	if r.Passed {
		fmt.Printf("%sPASS%s %s: %s\n", colorize("\033[32m"), colorize("\033[0m"), r.File, r.Run)
		return
	}
	fmt.Printf("%sFAIL%s %s: %s\n", colorize("\033[31m"), colorize("\033[0m"), r.File, r.Run)
	for _, f := range r.Failures {
		fmt.Printf("    - %s\n", f)
	}
}
