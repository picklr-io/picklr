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

var (
	testJSON   bool
	testFilter string
)

func init() {
	testCmd.Flags().BoolVar(&testJSON, "json", false, "Print the results as JSON")
	testCmd.Flags().StringVar(&testFilter, "filter", "", "Only run the runs whose name contains this text")
}

// testReport is what `picklr test --json` prints.
type testReport struct {
	Passed int          `json:"passed"`
	Failed int          `json:"failed"`
	Runs   []testResult `json:"runs"`
}

// testResult is the outcome of one run.
type testResult struct {
	File     string   `json:"file"`
	Run      string   `json:"run"`
	Command  string   `json:"command,omitempty"`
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
		// The file's runs share a throwaway state: apply runs add to it,
		// later runs plan against it.
		ts := &testState{state: &ir.State{Version: 1, Lineage: state.NewLineage()}}
		for _, run := range tf.Runs {
			if testFilter != "" && !strings.Contains(run.Name, testFilter) {
				continue
			}
			r := testResult{File: rel, Run: run.Name, Command: run.Command, Failures: runTestRun(ctx, configPath, run, ts)}
			r.Passed = len(r.Failures) == 0
			results = append(results, r)
			printTestResult(r)
		}
		if len(ts.state.Resources) > 0 {
			if err := destroyTestState(ctx, ts); err != nil {
				r := testResult{File: rel, Run: "(destroy)", Failures: []string{err.Error()}}
				results = append(results, r)
				printTestResult(r)
			}
		}
	}

	passed := 0
	for _, r := range results {
		if r.Passed {
			passed++
		}
	}
	if testFilter != "" && len(results) == 0 {
		return fmt.Errorf("no runs match --filter %q", testFilter)
	}
	if testJSON {
		if results == nil {
			results = []testResult{}
		}
		if err := printJSON(testReport{Passed: passed, Failed: len(results) - passed, Runs: results}); err != nil {
			return err
		}
	} else {
		fmt.Printf("\n%d passed, %d failed\n", passed, len(results)-passed)
	}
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

// testState is the state a test file's runs share, and the configuration
// that last applied to it, whose provider settings destroy uses.
type testState struct {
	state *ir.State
	cfg   *ir.Config
}

// runTestRun plans (and for an apply run, applies) the configuration at
// configPath as run says and returns each expectation that failed.
func runTestRun(ctx context.Context, configPath string, run *ir.TestRun, ts *testState) []string {
	props := map[string]string{}
	for k, v := range externalProps {
		props[k] = v
	}
	for k, v := range run.Props {
		props[k] = v
	}

	cfg, plan, eng, err := planTestRun(ctx, configPath, props, ts.state)
	if err == nil && run.Command == "apply" {
		ts.cfg = cfg
		var applied *ir.State
		applied, err = eng.ApplyPlan(ctx, plan, ts.state)
		if applied != nil {
			ts.state = applied
		}
		if err != nil {
			err = fmt.Errorf("apply failed: %w", err)
		}
	}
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
	var applied *ir.State
	if run.Command == "apply" {
		applied = ts.state
	}
	return checkTestExpect(run.Expect, cfg, plan, applied)
}

// destroyTestState destroys what a test file's apply runs made.
func destroyTestState(ctx context.Context, ts *testState) error {
	cfg := &ir.Config{}
	if ts.cfg != nil {
		cfg = ts.cfg
	}
	registry := provider.NewRegistry()
	if err := loadStateProviders(registry, ts.state); err != nil {
		return err
	}
	eng := engine.NewEngine(registry)
	plan, err := eng.CreatePlan(ctx, destroyConfig(cfg), ts.state)
	if err != nil {
		return fmt.Errorf("planning the destroy of what the runs applied: %w", err)
	}
	if _, err := eng.ApplyPlan(ctx, plan, ts.state); err != nil {
		return fmt.Errorf("destroying what the runs applied (left behind: %s): %w", strings.Join(stateAddressList(ts.state), ", "), err)
	}
	return nil
}

func stateAddressList(st *ir.State) []string {
	addrs := make([]string, 0, len(st.Resources))
	for _, r := range st.Resources {
		addrs = append(addrs, r.Address())
	}
	return addrs
}

// planTestRun plans the configuration against st.
func planTestRun(ctx context.Context, configPath string, props map[string]string, st *ir.State) (*ir.Config, *ir.Plan, *engine.Engine, error) {
	dir := filepath.Dir(configPath)
	evaluator := eval.NewEvaluator(dir)
	cfg, err := evaluator.LoadConfig(ctx, filepath.Base(configPath), props)
	if err != nil {
		return nil, nil, nil, err
	}
	if err := engine.ValidateConfig(cfg); err != nil {
		return nil, nil, nil, err
	}
	registry := provider.NewRegistry()
	if err := loadRequiredProviders(registry, cfg); err != nil {
		return nil, nil, nil, err
	}
	if err := loadStateProviders(registry, st); err != nil {
		return nil, nil, nil, err
	}
	eng := engine.NewEngine(registry)
	eng.RemoteState = remoteStateReader(dir, evaluator)
	plan, err := eng.CreatePlan(ctx, cfg, st.Clone())
	if err != nil {
		return nil, nil, nil, err
	}
	return cfg, plan, eng, nil
}

// checkTestExpect compares a plan with what a run expects. After an apply
// run, applied is the new state: outputs, checks and attributes come from it.
func checkTestExpect(expect *ir.TestExpect, cfg *ir.Config, plan *ir.Plan, applied *ir.State) []string {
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
	if applied != nil {
		outputs = applied.Outputs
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

	checkResults := plan.CheckResults
	if applied != nil {
		checkResults = engine.EvaluateChecks(cfg.Checks, applied, nil)
	}
	checks := map[string]string{}
	for _, r := range checkResults {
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

	if len(expect.Attributes) > 0 {
		failures = append(failures, checkTestAttributes(expect.Attributes, applied)...)
	}
	return failures
}

// checkTestAttributes compares resources' attributes after an apply run
// with what it expects: an output the provider returned, else the input.
func checkTestAttributes(expected map[string]map[string]any, applied *ir.State) []string {
	if applied == nil {
		return []string{"attributes can only be checked by an apply run"}
	}
	byAddr := map[string]*ir.ResourceState{}
	for _, r := range applied.Resources {
		byAddr[r.Address()] = r
	}
	var failures []string
	for _, addr := range sortedKeys(expected) {
		rs, ok := byAddr[addr]
		if !ok {
			failures = append(failures, fmt.Sprintf("%s: expected attributes, but it isn't in state after apply", addr))
			continue
		}
		for _, attr := range sortedKeys(expected[addr]) {
			want := expected[addr][attr]
			got, ok := rs.Outputs[attr]
			if !ok {
				got, ok = rs.Inputs[attr]
			}
			switch {
			case !ok:
				failures = append(failures, fmt.Sprintf("%s.%s: expected %s, but it has no such attribute", addr, attr, testValue(want)))
			case !sameTestValue(want, got):
				failures = append(failures, fmt.Sprintf("%s.%s: expected %s, got %s", addr, attr, testValue(want), testValue(got)))
			}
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
	if testJSON {
		return
	}
	if r.Passed {
		fmt.Printf("%sPASS%s %s: %s\n", colorize("\033[32m"), colorize("\033[0m"), r.File, r.Run)
		return
	}
	fmt.Printf("%sFAIL%s %s: %s\n", colorize("\033[31m"), colorize("\033[0m"), r.File, r.Run)
	for _, f := range r.Failures {
		fmt.Printf("    - %s\n", f)
	}
}
