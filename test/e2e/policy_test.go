package e2e

import (
	"os"
	"path/filepath"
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

	write(`{"rules": [{"name": "typo", "condition": "property_equal", "property": "x"}]}`)
	out, err = run(t, dir, "policy-check", "-p", policy, planFile)
	require.Error(t, err)
	assert.Contains(t, out, `unknown condition "property_equal"`)
}
