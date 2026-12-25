// Package e2e exercises the picklr binary end to end. It needs the `pkl` CLI on
// PATH (pkl-go evaluates configurations through it) and is skipped otherwise.
package e2e

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var picklrBin string

// pluginDir holds the example provider plugin (examples/plugin-file),
// built for tests that use it.
var pluginDir string

func TestMain(m *testing.M) {
	if _, err := exec.LookPath("pkl"); err != nil {
		// Nothing to run without pkl; report success so `go test ./...` stays green.
		os.Stdout.WriteString("skipping e2e tests: pkl CLI not found on PATH\n")
		os.Exit(0)
	}

	dir, err := os.MkdirTemp("", "picklr-e2e-bin")
	if err != nil {
		panic(err)
	}
	picklrBin = filepath.Join(dir, "picklr")
	if runtime.GOOS == "windows" {
		picklrBin += ".exe"
	}
	build := exec.Command("go", "build", "-o", picklrBin, "github.com/picklr-io/picklr/cmd/picklr")
	build.Stdout, build.Stderr = os.Stdout, os.Stderr
	if err := build.Run(); err != nil {
		panic("building picklr: " + err.Error())
	}
	pluginDir = filepath.Join(dir, "plugins")
	plugin := exec.Command("go", "build", "-o", filepath.Join(pluginDir, "picklr-provider-file"+filepath.Ext(picklrBin)),
		"github.com/picklr-io/picklr/examples/plugin-file")
	plugin.Stdout, plugin.Stderr = os.Stdout, os.Stderr
	if err := plugin.Run(); err != nil {
		panic("building the example provider plugin: " + err.Error())
	}

	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

func run(t *testing.T, dir string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command(picklrBin, append([]string{"--no-color"}, args...)...)
	cmd.Dir = dir
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	return out.String(), err
}

func mustRun(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := run(t, dir, args...)
	require.NoError(t, err, "picklr %s failed:\n%s", strings.Join(args, " "), out)
	return out
}

func writeConfig(t *testing.T, dir, body string) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "main.pkl"), []byte(body), 0o644))
}

const nullConfig = `amends "picklr:/Config.pkl"
import "picklr:/null/Resource.pkl" as Null

resources {
  new Null.Resource { name = "db"; triggers { ["version"] = "%s" } }
  new Null.Resource {
    name = "app"
    dependsOn { "db" }
    triggers { ["db_id"] = "ptr://null_resource/db/id" }
  }
}

outputs { ["greeting"] = "hello \"picklr\" \\(raw)" }
`

func TestLifecycle_NullProvider(t *testing.T) {
	dir := t.TempDir()

	out := mustRun(t, dir, "init")
	assert.Contains(t, out, "initialized successfully")
	assert.FileExists(t, filepath.Join(dir, ".picklr", "state.pkl"))

	// The generated template must be valid as-is.
	mustRun(t, dir, "validate")

	writeConfig(t, dir, strings.Replace(nullConfig, "%s", "1", 1))
	mustRun(t, dir, "validate")

	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "Create:  2")
	// Dependencies are planned first.
	assert.Less(t, strings.Index(out, "null_resource.db"), strings.Index(out, "null_resource.app"))

	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "Apply complete! Resources: 2 added")

	stateFile, err := os.ReadFile(filepath.Join(dir, ".picklr", "state.pkl"))
	require.NoError(t, err)
	state := string(stateFile)
	assert.Contains(t, state, `amends "picklr:/State.pkl"`)
	assert.Contains(t, state, `type = "null_resource"`)
	assert.NotContains(t, state, `lineage = ""`)
	assert.Contains(t, state, `"null_resource.db"`, "dependencies are persisted")

	// A second plan against the saved state finds nothing to do.
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	out = mustRun(t, dir, "output", "greeting")
	assert.Contains(t, out, `hello "picklr" \(raw)`)

	out = mustRun(t, dir, "show")
	assert.Contains(t, out, "null_resource.app")

	// Changing a trigger replaces that resource, and app, whose trigger
	// references its new ID.
	writeConfig(t, dir, strings.Replace(nullConfig, "%s", "2", 1))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "Replace: 2")
	assert.Contains(t, out, `~ triggers = {"version":"1"} -> {"version":"2"}`)
	assert.Contains(t, out, `~ triggers = {"db_id":"ptr://null_resource/db/id"} -> {"db_id":"(known after apply)"}`)
	mustRun(t, dir, "apply", "--auto-approve")

	// Tainting forces a replacement even without config changes.
	mustRun(t, dir, "taint", "null_resource.app")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "null_resource.app will be replaced")
	mustRun(t, dir, "apply", "--auto-approve")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// A saved plan is rejected once another apply has moved the state on.
	writeConfig(t, dir, strings.Replace(nullConfig, "%s", "3", 1))
	mustRun(t, dir, "plan", "-o", "saved.json")
	mustRun(t, dir, "apply", "--auto-approve")
	out, err = run(t, dir, "apply", "--auto-approve", "saved.json")
	require.Error(t, err)
	assert.Contains(t, out, "saved plan is stale")

	out = mustRun(t, dir, "destroy", "--auto-approve")
	assert.Contains(t, out, "2 resources destroyed")
	// Dependents are destroyed before their dependencies.
	assert.Less(t, strings.Index(out, "null_resource.app: Destroying"), strings.Index(out, "null_resource.db: Destroying"))

	out = mustRun(t, dir, "show")
	assert.Contains(t, out, "Resources: 0")
}

func TestValidate_Errors(t *testing.T) {
	cases := map[string]struct {
		config string
		want   string
	}{
		"missing name": {
			config: `amends "picklr:/Config.pkl"
import "picklr:/null/Resource.pkl" as Null
resources { new Null.Resource {} }
`,
			want: "name",
		},
		"duplicate address": {
			config: `amends "picklr:/Config.pkl"
import "picklr:/null/Resource.pkl" as Null
resources {
  new Null.Resource { name = "a" }
  new Null.Resource { name = "a" }
}
`,
			want: "duplicate resource address null_resource.a",
		},
		"unknown dependency": {
			config: `amends "picklr:/Config.pkl"
import "picklr:/null/Resource.pkl" as Null
resources { new Null.Resource { name = "a"; dependsOn { "nope" } } }
`,
			want: "unknown resource nope",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			writeConfig(t, dir, tc.config)
			out, err := run(t, dir, "plan")
			require.Error(t, err)
			assert.Contains(t, out, tc.want)
			assert.Equal(t, 1, strings.Count(out, "Error:"), "errors are printed once:\n%s", out)
			assert.NotContains(t, out, "Usage:")
		})
	}
}

func TestResourceTypes_AWS(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, `amends "picklr:/Config.pkl"
import "picklr:/aws/S3.pkl"
import "picklr:/aws/EC2.pkl"

aws {
  region = "us-east-1"
  vpcs { new EC2.Vpc { name = "main"; cidrBlock = "10.0.0.0/16" } }
  subnets { new EC2.Subnet { name = "a"; vpcId = "ptr://aws:EC2.Vpc/main/id"; cidrBlock = "10.0.1.0/24" } }
  buckets { new S3.Bucket { name = "logs"; bucket = "picklr-e2e-logs" } }
}
`)
	out := mustRun(t, dir, "plan")
	assert.Contains(t, out, "aws:S3.Bucket.logs will be created")
	assert.Contains(t, out, "aws:EC2.Vpc.main will be created")
	assert.Less(t, strings.Index(out, "aws:EC2.Vpc.main"), strings.Index(out, "aws:EC2.Subnet.a"))
}

func TestProviderSettings_AWSRegion(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, `amends "picklr:/Config.pkl"
import "picklr:/aws/S3.pkl"

aws {
  region = "eu-west-1"
  buckets { new S3.Bucket { name = "logs"; bucket = "picklr-e2e-logs" } }
}
`)
	out := mustRun(t, dir, "plan", "--json")
	var plan struct {
		Providers map[string]map[string]any `json:"providers"`
	}
	require.NoError(t, json.Unmarshal([]byte(out), &plan), out)
	assert.Equal(t, "eu-west-1", plan.Providers["aws"]["region"])
}

// namedEntry is a directory entry renamed to its path below examples/.
type namedEntry struct {
	os.DirEntry
	name string
}

func (e namedEntry) Name() string { return e.name }

// TestExamples plans every example configuration in the repository.
func TestExamples(t *testing.T) {
	t.Setenv("PICKLR_PLUGIN_PATH", pluginDir) // for examples/plugin-file
	t.Setenv("PICKLR_PLUGIN_LOCK", "off")     // and don't write its lock into the repository
	root, err := filepath.Abs(filepath.Join("..", "..", "examples"))
	require.NoError(t, err)
	entries, err := os.ReadDir(root)
	require.NoError(t, err)

	// An example made of several configurations keeps each in its own
	// subdirectory, e.g. examples/remote-state/network.
	var nested []os.DirEntry
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if _, err := os.Stat(filepath.Join(root, e.Name(), "main.pkl")); err == nil {
			continue
		}
		subs, _ := os.ReadDir(filepath.Join(root, e.Name()))
		for _, sub := range subs {
			if sub.IsDir() {
				if _, err := os.Stat(filepath.Join(root, e.Name(), sub.Name(), "main.pkl")); err == nil {
					nested = append(nested, namedEntry{sub, e.Name() + "/" + sub.Name()})
				}
			}
		}
	}

	for _, e := range append(entries, nested...) {
		var dir, file string
		switch {
		case e.IsDir():
			dir, file = filepath.Join(root, e.Name()), "main.pkl"
			if _, err := os.Stat(filepath.Join(dir, file)); err != nil {
				continue
			}
		case strings.HasSuffix(e.Name(), ".pkl"):
			dir, file = root, e.Name()
		default:
			continue
		}
		t.Run(e.Name(), func(t *testing.T) {
			// Examples carry no state, so this plans every resource for creation.
			// `plan` never writes state, so the repository stays untouched.
			out, err := run(t, dir, "plan", file)
			require.NoError(t, err, out)
			assert.Contains(t, out, "Plan Summary")
			// An example's own tests pass (they use a throwaway state).
			if file == "main.pkl" && dirExists(filepath.Join(dir, "tests")) {
				out, err := run(t, dir, "test")
				require.NoError(t, err, out)
				assert.Contains(t, out, " 0 failed")
			}
		})
	}
}

func dirExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
