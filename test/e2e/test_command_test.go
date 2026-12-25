package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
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

// TestTestCommand_Apply checks that apply runs share a throwaway state that
// later runs plan against, and that it is destroyed afterwards.
func TestTestCommand_Apply(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, testedConfig)
	writeTestFile(t, dir, "apply.pkl", `amends "picklr:/Test.pkl"

runs {
  new {
    name = "first apply"
    command = "apply"
    expect {
      actions { ["null_resource.db"] = "CREATE" }
      outputs { ["env"] = "dev"; ["db_id"] = "null-db" }
      checks { ["not-prod"] = "pass" }
      attributes {
        ["null_resource.db"] { ["id"] = "null-db"; ["triggers"] = new Mapping { ["env"] = "dev" } }
      }
    }
  }
  new {
    name = "nothing left to do"
    expect { actions { ["null_resource.db"] = "NOOP"; ["null_resource.app-1"] = "NOOP" } }
  }
  new {
    name = "a second replica is added"
    command = "apply"
    props { ["replicas"] = "2" }
    expect { actions { ["null_resource.app-1"] = "NOOP"; ["null_resource.app-2"] = "CREATE" } }
  }
  new {
    name = "scaling back down deletes it"
    expect { actions { ["null_resource.app-2"] = "DELETE" } }
  }
}
`)
	out := mustRun(t, dir, "test")
	assert.Contains(t, out, "4 passed, 0 failed")
	assert.NotContains(t, out, "(destroy)")
	assert.NoFileExists(t, filepath.Join(dir, ".picklr", "state.pkl"))

	// Attributes need an apply run.
	writeTestFile(t, dir, "apply.pkl", `amends "picklr:/Test.pkl"

runs {
  new {
    name = "plan only"
    expect { attributes { ["null_resource.db"] { ["id"] = "x" } } }
  }
}
`)
	out, err := run(t, dir, "test")
	require.Error(t, err, out)
	assert.Contains(t, out, "attributes can only be checked by an apply run")
}

// TestTestCommand_AWS checks that what apply runs create is destroyed when
// the file ends, even after a failed run.
func TestTestCommand_AWS(t *testing.T) {
	endpoint := os.Getenv(awsEndpointEnv)
	if endpoint == "" {
		t.Skipf("set %s to an AWS emulator endpoint to run", awsEndpointEnv)
	}
	t.Setenv("PICKLR_STRICT_DECODE", "1")
	resetEmulator(t, endpoint)

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(`amends "picklr:/Config.pkl"
import "picklr:/aws/SQS.pkl"

aws {
  region = "us-east-1"
  endpoint = %q
  accessKey = "test"
  secretKey = "test"
  queues {
    new SQS.Queue { name = "jobs"; queueName = "picklr-test-jobs"; visibilityTimeout = 45 }
  }
}
`, endpoint))
	writeTestFile(t, dir, "queue.pkl", `amends "picklr:/Test.pkl"

runs {
  new {
    name = "creates the queue"
    command = "apply"
    expect { attributes { ["aws:SQS.Queue.jobs"] { ["visibility_timeout"] = 45 } } }
  }
  new {
    name = "a wrong expectation"
    expect { actions { ["aws:SQS.Queue.jobs"] = "CREATE" } }
  }
}
`)
	out, err := run(t, dir, "test")
	require.Error(t, err, out)
	assert.Contains(t, out, "PASS tests/queue.pkl: creates the queue")
	assert.Contains(t, out, "aws:SQS.Queue.jobs: expected CREATE, got NOOP")
	assert.NotContains(t, out, "(destroy)")

	cfg, err := config.LoadDefaultConfig(context.Background(),
		config.WithRegion("us-east-1"),
		config.WithBaseEndpoint(endpoint),
		config.WithCredentialsProvider(credentials.NewStaticCredentialsProvider("test", "test", "")),
	)
	require.NoError(t, err)
	queues, err := sqs.NewFromConfig(cfg).ListQueues(context.Background(), &sqs.ListQueuesInput{QueueNamePrefix: aws.String("picklr-test-")})
	require.NoError(t, err)
	assert.Empty(t, queues.QueueUrls, "the test's queue is destroyed")
}

// TestTestCommand_JSONFilter checks --json and --filter.
func TestTestCommand_JSONFilter(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, testedConfig)
	writeTestFile(t, dir, "plan.pkl", `amends "picklr:/Test.pkl"

runs {
  new { name = "dev creates"; expect { actions { ["null_resource.db"] = "CREATE" } } }
  new { name = "prod fails the check"; props { ["env"] = "prod" }; expect { checks { ["not-prod"] = "pass" } } }
}
`)
	out, _, err := runStdout(t, dir, "test", "--json")
	require.Error(t, err)
	var report struct {
		FormatVersion string `json:"format_version"`
		Passed        int    `json:"passed"`
		Failed        int    `json:"failed"`
		Runs          []struct {
			File     string   `json:"file"`
			Run      string   `json:"run"`
			Command  string   `json:"command"`
			Passed   bool     `json:"passed"`
			Failures []string `json:"failures"`
		} `json:"runs"`
	}
	require.NoError(t, json.Unmarshal([]byte(out), &report), out)
	assert.NotEmpty(t, report.FormatVersion)
	assert.Equal(t, 1, report.Passed)
	assert.Equal(t, 1, report.Failed)
	require.Len(t, report.Runs, 2)
	assert.Equal(t, "tests/plan.pkl", report.Runs[0].File)
	assert.Equal(t, "plan", report.Runs[0].Command)
	assert.Equal(t, []string{"check not-prod: expected pass, got fail"}, report.Runs[1].Failures)

	out = mustRun(t, dir, "test", "--filter", "dev")
	assert.Contains(t, out, "PASS tests/plan.pkl: dev creates")
	assert.NotContains(t, out, "prod fails")
	assert.Contains(t, out, "1 passed, 0 failed")

	out, err = run(t, dir, "test", "--filter", "nothing")
	require.Error(t, err)
	assert.Contains(t, out, `no runs match --filter "nothing"`)
}
