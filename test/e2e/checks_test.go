package e2e

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// checksConfig has a resource whose triggers the checks test, with the
// version filled in.
const checksConfig = `amends "picklr:/Config.pkl"
import "picklr:/null/Resource.pkl" as Null

resources {
  new Null.Resource { name = "web"; triggers { ["status"] = "%s" } }
}

checks {
  new { name = "web-running"; value = "ptr://null_resource/web/triggers.status"; equals = "running"; message = "web isn't running" }
  new { name = "web-has-id"; value = "ptr://null_resource/web/id" }
  new { name = "status-known"; value = "ptr://null_resource/web/triggers.status"; oneOf { "running"; "stopped" } }
  new { name = "id-shape"; value = "ptr://null_resource/web/id"; matches = "^null-" }
}
`

func TestChecks(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	writeConfig(t, dir, fmt.Sprintf(checksConfig, "running"))

	out := mustRun(t, dir, "plan")
	assert.Contains(t, out, "Checks: 0 passed, 4 not known yet.")
	assert.Contains(t, out, "check web-running: known after apply")

	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "Checks: 4 passed.")

	writeConfig(t, dir, fmt.Sprintf(checksConfig, "stopped"))
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "Apply complete!")
	assert.Contains(t, out, "Checks: 3 passed, 1 failed.")
	assert.Contains(t, out, "Warning: check web-running failed: web isn't running")

	// With nothing to change, plan and apply test the checks against state.
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "Checks: 3 passed, 1 failed.")

	out = mustRun(t, dir, "apply", "--auto-approve", "--json")
	var result struct {
		Checks []struct {
			Name, Status, Message string
			Value                 any
		} `json:"checks"`
	}
	require.NoError(t, json.Unmarshal([]byte(out), &result), out)
	require.Len(t, result.Checks, 4)
	assert.Equal(t, "fail", result.Checks[0].Status)
	assert.Equal(t, "stopped", result.Checks[0].Value)
	assert.Equal(t, "pass", result.Checks[1].Status)
}

func TestChecks_Invalid(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	writeConfig(t, dir, strings.Replace(fmt.Sprintf(checksConfig, "running"), `"^null-"`, `"(["`, 1))
	out, err := run(t, dir, "validate")
	require.Error(t, err)
	assert.Contains(t, out, "check id-shape: matches")
}

const postconditionConfig = `amends "picklr:/Config.pkl"
import "picklr:/null/Resource.pkl" as Null

resources {
  new Null.Resource {
    name = "web"
    triggers { ["status"] = "%s" }
    lifecycle { postconditions { new { attribute = "triggers.status"; equals = "running" } } }
  }
  new Null.Resource { name = "app"; triggers { ["web"] = "ptr://null_resource/web/id" } }
}
`

func TestPostconditions(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	writeConfig(t, dir, fmt.Sprintf(postconditionConfig, "stopped"))

	out, err := run(t, dir, "apply", "--auto-approve")
	require.Error(t, err, out)
	assert.Contains(t, out, `postcondition failed for null_resource.web: triggers.status: "stopped" is not "running"`)
	list := mustRun(t, dir, "state", "list")
	assert.Contains(t, list, "null_resource.web", "state records the resource as it is")
	assert.NotContains(t, list, "null_resource.app", "dependents aren't created")

	writeConfig(t, dir, fmt.Sprintf(postconditionConfig, "running"))
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "Apply complete!")
	assert.Contains(t, mustRun(t, dir, "state", "list"), "null_resource.app")
}

func TestCheckCommand(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	writeConfig(t, dir, fmt.Sprintf(checksConfig, "running"))
	mustRun(t, dir, "apply", "--auto-approve")

	out := mustRun(t, dir, "check")
	assert.Contains(t, out, "Checks: 4 passed.")
	out = mustRun(t, dir, "check", "--refresh")
	assert.Contains(t, out, "Reading resources... OK")
	assert.Contains(t, out, "Checks: 4 passed.")

	// The configuration changes but isn't applied: the checks see state.
	writeConfig(t, dir, strings.Replace(fmt.Sprintf(checksConfig, "running"), `equals = "running"`, `equals = "stopped"`, 1))
	out, err := run(t, dir, "check", "--json")
	require.Error(t, err)
	var results []map[string]any
	require.NoError(t, json.Unmarshal([]byte(out[:strings.LastIndex(out, "]")+1]), &results), out)
	require.Len(t, results, 4)
	assert.Equal(t, "web-running", results[0]["name"])
	assert.Equal(t, "fail", results[0]["status"])
	assert.Equal(t, "running", results[0]["value"])

	mustRun(t, dir, "state", "rm", "null_resource.web")
	out, err = run(t, dir, "check")
	require.Error(t, err)
	assert.Contains(t, out, "check web-has-id: reference ptr://null_resource/web/id didn't resolve")
	assert.Contains(t, out, "4 of 4 check(s) failed or couldn't be tested")
}
