package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestPolicyCheck checks policy-check on a saved plan with rules spelled
// as in docs/ci-cd.md, and that a misspelled condition is an error.
func TestPolicyCheck(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	writeConfig(t, dir, `amends "picklr:/Config.pkl"
import "picklr:/null/Resource.pkl" as Null

resources { new Null.Resource { name = "app"; triggers { ["tier"] = "web" } } }
`)
	planFile := filepath.Join(dir, "plan.json")
	mustRun(t, dir, "plan", "-o", planFile)

	policy := filepath.Join(dir, "policy.json")
	write := func(body string) {
		require.NoError(t, os.WriteFile(policy, []byte(body), 0o644))
	}

	write(`{"rules": [{"name": "no-creates", "type": "deny_action", "action": "CREATE", "severity": "warning"}]}`)
	out := mustRun(t, dir, "policy-check", "-p", policy, planFile)
	assert.Contains(t, out, "[WARN] no-creates")
	assert.Contains(t, out, "0 error(s), 1 warning(s)")

	write(`{"rules": [{"name": "tier", "type": "property_equals", "property": "triggers.tier", "value": "db", "severity": "error"}]}`)
	out, err := run(t, dir, "policy-check", "-p", policy, planFile)
	require.Error(t, err)
	assert.Contains(t, out, "property triggers.tier is web")

	// --json: one object; exit 1 still marks the error.
	out, err = run(t, dir, "policy-check", "--json", "-p", policy, planFile)
	require.Error(t, err)
	var report struct {
		Violations []struct{ Rule, Severity, Address, Message string } `json:"violations"`
		Errors     int                                                 `json:"errors"`
		Warnings   int                                                 `json:"warnings"`
		Passed     bool                                                `json:"passed"`
	}
	jsonEnd := strings.LastIndex(out, "}")
	require.NoError(t, json.Unmarshal([]byte(out[:jsonEnd+1]), &report), out)
	require.Len(t, report.Violations, 1)
	assert.Equal(t, "tier", report.Violations[0].Rule)
	assert.Equal(t, "error", report.Violations[0].Severity)
	assert.Equal(t, "null_resource.app", report.Violations[0].Address)
	assert.Equal(t, 1, report.Errors)
	assert.False(t, report.Passed)

	write(`{"rules": [{"name": "typo", "condition": "property_equal", "property": "x"}]}`)
	out, err = run(t, dir, "policy-check", "-p", policy, planFile)
	require.Error(t, err)
	assert.Contains(t, out, `unknown condition "property_equal"`)
}
