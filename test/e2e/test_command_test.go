package e2e

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testedConfig = `amends "picklr:/Config.pkl"
import "picklr:/null/Resource.pkl" as Null

local env = read?("prop:env") ?? "dev"
local replicas = (read?("prop:replicas") ?? "1").toInt()

resources {
  new Null.Resource { name = "db"; triggers { ["env"] = env } }
  for (i in IntSeq(1, replicas)) {
    new Null.Resource {
      name = "app-\(i)"
      triggers { ["db_id"] = "ptr://null_resource/db/id" }
    }
  }
}

outputs {
  ["env"] = env
  ["db_id"] = "ptr://null_resource/db/id"
}

checks {
  new { name = "not-prod"; value = env; notEquals = "prod" }
}
`

func writeTestFile(t *testing.T, dir, name, body string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "tests"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "tests", name), []byte(body), 0o644))
}

// TestTestCommand checks that picklr test plans each run with its own
// properties and reports expectations that fail.
func TestTestCommand(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, testedConfig)
	writeTestFile(t, dir, "plan.pkl", `amends "picklr:/Test.pkl"

runs {
  new {
    name = "defaults"
    expect {
      actions {
        ["null_resource.db"] = "CREATE"
        ["null_resource.app-1"] = "CREATE"
      }
      outputs {
        ["env"] = "dev"
        ["db_id"] = "(known after apply)"
      }
      checks { ["not-prod"] = "pass" }
    }
  }
  new {
    name = "three replicas in staging"
    props { ["env"] = "staging"; ["replicas"] = "3" }
    expect {
      actions { ["null_resource.app-3"] = "CREATE" }
      outputs { ["env"] = "staging" }
    }
  }
  new {
    name = "bad replicas"
    props { ["replicas"] = "many" }
    expectError = "many"
  }
}
`)

	out := mustRun(t, dir, "test")
	assert.Contains(t, out, "PASS tests/plan.pkl: defaults")
	assert.Contains(t, out, "PASS tests/plan.pkl: three replicas in staging")
	assert.Contains(t, out, "PASS tests/plan.pkl: bad replicas")
	assert.Contains(t, out, "3 passed, 0 failed")
	// The configuration's own state is left alone.
	assert.NoFileExists(t, filepath.Join(dir, ".picklr", "state.pkl"))

	writeTestFile(t, dir, "wrong.pkl", `amends "picklr:/Test.pkl"

runs {
  new {
    name = "prod"
    props { ["env"] = "prod" }
    expect {
      actions {
        ["null_resource.db"] = "UPDATE"
        ["null_resource.cache"] = "CREATE"
      }
      outputs { ["env"] = "dev" }
      checks { ["not-prod"] = "pass" }
    }
  }
  new {
    name = "no error"
    expectError = "boom"
  }
}
`)
	out, err := run(t, dir, "test")
	require.Error(t, err, out)
	assert.Contains(t, out, "FAIL tests/wrong.pkl: prod")
	assert.Contains(t, out, "null_resource.db: expected UPDATE, got CREATE")
	assert.Contains(t, out, "null_resource.cache: expected CREATE, but the configuration has no such resource")
	assert.Contains(t, out, `output env: expected "dev", got "prod"`)
	assert.Contains(t, out, "check not-prod: expected pass, got fail")
	assert.Contains(t, out, `expected an error containing "boom", but the plan succeeded`)
	assert.Contains(t, out, "3 passed, 2 failed")

	// Naming a file runs only that one.
	out = mustRun(t, dir, "test", "tests/plan.pkl")
	assert.Contains(t, out, "3 passed, 0 failed")
}

// TestTestCommand_NoTests checks the message when there is nothing to run.
func TestTestCommand_NoTests(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, testedConfig)
	out, err := run(t, dir, "test")
	require.Error(t, err)
	assert.Contains(t, out, "no tests: put test files")
}
