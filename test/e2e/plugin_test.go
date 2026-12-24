package e2e

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// copyPluginExample copies examples/plugin-file into dir, pointing its
// imports at the schemas embedded in picklr.
func copyPluginExample(t *testing.T, dir string) {
	t.Helper()
	src := filepath.Join("..", "..", "examples", "plugin-file")
	for _, name := range []string{"main.pkl", "File.pkl"} {
		data, err := os.ReadFile(filepath.Join(src, name))
		require.NoError(t, err)
		text := strings.NewReplacer(
			`"../../pkg/schemas/Config.pkl"`, `"picklr:/Config.pkl"`,
			`"../../pkg/schemas/Resource.pkl"`, `"picklr:/Resource.pkl"`,
		).Replace(string(data))
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644))
	}
}

// A provider that isn't compiled in runs from a picklr-provider-<name>
// plugin: it plans, applies, references, detects drift, imports, reads data
// and destroys like a built-in one, and its settings reach it.
func TestProviderPlugin(t *testing.T) {
	dir := t.TempDir()
	copyPluginExample(t, dir)
	env := []string{"PICKLR_PLUGIN_PATH=" + pluginDir}
	runP := func(args ...string) string {
		t.Helper()
		out, err := runEnv(t, dir, env, args...)
		require.NoError(t, err, "picklr %s:\n%s", strings.Join(args, " "), out)
		return out
	}

	runP("init")
	out := runP("apply", "--auto-approve")
	assert.Contains(t, out, "2 added")
	greeting, err := os.ReadFile(filepath.Join(dir, "out", "greeting.txt"))
	require.NoError(t, err, "the root setting reached the plugin")
	assert.Equal(t, "Hello from a provider plugin\n", string(greeting))
	sum, err := os.ReadFile(filepath.Join(dir, "out", "greeting.sha256"))
	require.NoError(t, err)
	assert.Len(t, string(sum), 64, "a ptr:// reference to the plugin's output resolved")
	assert.Contains(t, runP("plan"), "No changes")

	require.NoError(t, os.WriteFile(filepath.Join(dir, "out", "greeting.txt"), []byte("edited\n"), 0o644))
	out = runP("plan", "--refresh")
	assert.Contains(t, out, "file.greeting will be updated in-place")
	runP("apply", "--auto-approve", "--refresh")
	greeting, _ = os.ReadFile(filepath.Join(dir, "out", "greeting.txt"))
	assert.Equal(t, "Hello from a provider plugin\n", string(greeting), "drift was restored")

	require.NoError(t, os.Remove(filepath.Join(dir, "out", "greeting.sha256")))
	runP("refresh")
	assert.NotContains(t, runP("state", "list"), "file.checksum", "a deleted file leaves state")
	runP("state", "rm", "file.greeting")
	out = runP("import", "file.greeting", "greeting.txt")
	assert.Contains(t, runP("state", "list"), "file.greeting", out)

	runP("destroy", "--auto-approve")
	_, err = os.Stat(filepath.Join(dir, "out", "greeting.txt"))
	assert.True(t, os.IsNotExist(err), "destroy removed the file")
}

// Plugins are found in the project's .picklr/plugins without any setting,
// and a provider with no plugin names where it looked.
func TestProviderPluginDiscovery(t *testing.T) {
	dir := t.TempDir()
	copyPluginExample(t, dir)
	mustRun(t, dir, "init")

	out, err := run(t, dir, "plan")
	require.Error(t, err)
	assert.Contains(t, out, "picklr-provider-file")
	assert.Contains(t, out, filepath.Join(".picklr", "plugins"))

	exe := "picklr-provider-file" + filepath.Ext(picklrBin)
	data, err := os.ReadFile(filepath.Join(pluginDir, exe))
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Join(dir, ".picklr", "plugins"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".picklr", "plugins", exe), data, 0o755))
	assert.Contains(t, mustRun(t, dir, "plan"), "Create:  2")
}

// A plugin's data sources are read like built-in ones.
func TestProviderPluginData(t *testing.T) {
	dir := t.TempDir()
	copyPluginExample(t, dir)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "motd.txt"), []byte("hi"), 0o644))
	writeConfig(t, dir, `amends "picklr:/Config.pkl"
import "File.pkl"

local motd = new File.FileData { name = "motd"; path = "motd.txt" }
data { motd }
outputs { ["sum"] = motd.output("sha256") }
`)
	env := []string{"PICKLR_PLUGIN_PATH=" + pluginDir}
	for _, args := range [][]string{{"init"}, {"apply", "--auto-approve"}} {
		out, err := runEnv(t, dir, env, args...)
		require.NoError(t, err, out)
	}
	out, err := runEnv(t, dir, env, "output", "sum", "--raw")
	require.NoError(t, err, out)
	assert.Equal(t, "8f434346648f6b96df89dda901c5176b10a6d83961dd3c1ac88b59b2dc327aa4", out)
}

// picklr providers says where each provider comes from: compiled in, the
// plugin serving it, or neither.
func TestProvidersShowsPlugins(t *testing.T) {
	dir := t.TempDir()
	copyPluginExample(t, dir)
	mustRun(t, dir, "init")

	out := mustRun(t, dir, "providers")
	assert.Contains(t, out, "file (not available: not compiled in, and no picklr-provider-file plugin found)")

	env := []string{"PICKLR_PLUGIN_PATH=" + pluginDir}
	out, err := runEnv(t, dir, env, "providers")
	require.NoError(t, err, out)
	exe := filepath.Join(pluginDir, "picklr-provider-file"+filepath.Ext(picklrBin))
	assert.Contains(t, out, "file (plugin: "+exe+")")
	assert.Contains(t, out, "settings: root")

	out, err = runEnv(t, dir, env, "providers", "--json")
	require.NoError(t, err, out)
	var doc struct {
		Providers []struct {
			Name    string `json:"name"`
			Builtin bool   `json:"builtin"`
			Source  string `json:"source"`
			Plugin  string `json:"plugin"`
		} `json:"providers"`
	}
	require.NoError(t, json.Unmarshal([]byte(out), &doc))
	require.Len(t, doc.Providers, 1)
	assert.Equal(t, "plugin", doc.Providers[0].Source)
	assert.Equal(t, exe, doc.Providers[0].Plugin)
	assert.False(t, doc.Providers[0].Builtin)

	// The project's own .picklr/plugins is found from a path argument too.
	project := t.TempDir()
	copyPluginExample(t, project)
	data, err := os.ReadFile(exe)
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Join(project, ".picklr", "plugins"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(project, ".picklr", "plugins", filepath.Base(exe)), data, 0o755))
	out = mustRun(t, dir, "providers", project)
	assert.Contains(t, out, "file (plugin: "+filepath.Join(project, ".picklr", "plugins", filepath.Base(exe))+")")
}

// A plugin's checksum is recorded the first time it is used, and a
// different executable is refused until providers lock records it.
func TestProviderPluginLock(t *testing.T) {
	dir := t.TempDir()
	copyPluginExample(t, dir)
	env := []string{"PICKLR_PLUGIN_PATH=" + pluginDir}
	runP := func(args ...string) (string, error) {
		t.Helper()
		return runEnv(t, dir, env, args...)
	}
	mustP := func(args ...string) string {
		t.Helper()
		out, err := runP(args...)
		require.NoError(t, err, "picklr %s:\n%s", strings.Join(args, " "), out)
		return out
	}
	readLock := func() map[string]map[string]string {
		t.Helper()
		var lock struct {
			Providers map[string]map[string]string `json:"providers"`
		}
		data, err := os.ReadFile(filepath.Join(dir, ".picklr", "providers.lock"))
		require.NoError(t, err)
		require.NoError(t, json.Unmarshal(data, &lock))
		return lock.Providers
	}

	mustP("init")
	out := mustP("plan")
	assert.Contains(t, out, "Recorded the checksum of provider plugin")
	first := readLock()["file"]["sha256"]
	assert.Len(t, first, 64)
	assert.NotContains(t, mustP("plan"), "Recorded", "recorded once")

	// A different executable earlier on the search path is refused.
	exe := "picklr-provider-file" + filepath.Ext(picklrBin)
	data, err := os.ReadFile(filepath.Join(pluginDir, exe))
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Join(dir, ".picklr", "plugins"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".picklr", "plugins", exe), append(data, "changed"...), 0o755))
	out, err = runP("plan")
	require.Error(t, err)
	assert.Contains(t, out, "doesn't match .picklr/providers.lock")
	assert.Contains(t, out, "picklr providers lock file")

	out = mustP("providers", "lock")
	assert.Contains(t, out, "Recorded 1 provider plugin(s)")
	assert.NotEqual(t, first, readLock()["file"]["sha256"])
	assert.Contains(t, mustP("plan"), "Create:  2")

	// PICKLR_PLUGIN_LOCK=off skips the check, e.g. while developing a plugin.
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".picklr", "plugins", exe), append(data, "again"...), 0o755))
	_, err = runP("plan")
	require.Error(t, err)
	out, err = runEnv(t, dir, append(env, "PICKLR_PLUGIN_LOCK=off"), "plan")
	require.NoError(t, err, out)
	assert.NotContains(t, out, "Recorded")

	_, err = runP("providers", "lock", "aws")
	require.Error(t, err, "compiled-in providers aren't locked")
	_, err = runP("providers", "lock", "nope")
	require.Error(t, err)
	mustP("providers", "lock", "file")
}

// A configuration can import a plugin's schema from the plugin itself, as
// picklr:/plugins/<name>.pkl.
func TestProviderPluginSchema(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, `amends "picklr:/Config.pkl"
import "picklr:/plugins/file.pkl" as File

resources {
  new File.File { name = "note"; path = "note.txt"; content = "from the plugin's schema" }
}
`)
	env := []string{"PICKLR_PLUGIN_PATH=" + pluginDir}
	for _, args := range [][]string{{"init"}, {"validate"}, {"apply", "--auto-approve"}} {
		out, err := runEnv(t, dir, env, args...)
		require.NoError(t, err, "picklr %s:\n%s", strings.Join(args, " "), out)
	}
	data, err := os.ReadFile(filepath.Join(dir, "note.txt"))
	require.NoError(t, err)
	assert.Equal(t, "from the plugin's schema", string(data))

	out, err := run(t, dir, "validate")
	require.Error(t, err, "without the plugin its schema can't be found:\n%s", out)
	assert.Contains(t, out, "picklr-provider-file")

	writeConfig(t, dir, `amends "picklr:/Config.pkl"
import "picklr:/plugins/aws.pkl" as Aws
outputs { ["x"] = Aws.output }
`)
	out, err = runEnv(t, dir, env, "validate")
	require.Error(t, err)
	assert.Contains(t, out, "compiled in", out)
}

// providers schema prints a plugin's served schema, or lists (and with
// --module prints) a compiled-in provider's schema modules.
func TestProvidersSchema(t *testing.T) {
	dir := t.TempDir()
	env := []string{"PICKLR_PLUGIN_PATH=" + pluginDir}
	out, err := runEnv(t, dir, env, "providers", "schema", "file")
	require.NoError(t, err, out)
	assert.Contains(t, out, "class File extends Core.Resource")
	assert.Contains(t, out, `import "picklr:/Resource.pkl" as Core`)

	out = mustRun(t, dir, "providers", "schema", "aws")
	assert.Contains(t, out, "picklr:/aws/S3.pkl\n")
	assert.Contains(t, mustRun(t, dir, "providers", "schema", "aws", "--module", "S3"), "class Bucket")
	assert.Equal(t, "picklr:/null/Resource.pkl\n", mustRun(t, dir, "providers", "schema", "null"))

	out, err = run(t, dir, "providers", "schema", "aws", "--module", "Nope")
	require.Error(t, err)
	assert.Contains(t, out, "it has ACM")
	_, err = runEnv(t, dir, env, "providers", "schema", "file", "--module", "File")
	require.Error(t, err)
	out, err = run(t, dir, "providers", "schema", "file")
	require.Error(t, err)
	assert.Contains(t, out, "picklr-provider-file")
}

// A plugin started with -debug (plugin.ServeDebug) prints a
// PICKLR_REATTACH_PROVIDERS value; Picklr then uses that process instead
// of starting one, and leaves it running between commands.
func TestProviderPluginReattach(t *testing.T) {
	dir := t.TempDir()
	copyPluginExample(t, dir)

	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, filepath.Join(pluginDir, "picklr-provider-file"), "-debug")
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.Dir = dir // the example resolves its root setting from its own directory
	stdout, err := cmd.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, cmd.Start())
	t.Cleanup(func() {
		cancel()
		_ = cmd.Wait()
	})

	var reattach string
	scanner := bufio.NewScanner(stdout)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if v, ok := strings.CutPrefix(line, "export PICKLR_REATTACH_PROVIDERS="); ok {
			reattach = strings.Trim(v, "'")
			break
		}
	}
	require.NotEmpty(t, reattach, "the plugin printed its reattach value")
	go func() { _, _ = io.Copy(io.Discard, stdout) }()

	// No PICKLR_PLUGIN_PATH: the plugin is found only through the reattach value.
	env := []string{"PICKLR_REATTACH_PROVIDERS=" + reattach}
	out, err := runEnv(t, dir, env, "init")
	require.NoError(t, err, out)
	out, err = runEnv(t, dir, env, "apply", "--auto-approve")
	require.NoError(t, err, out)
	assert.Contains(t, out, "2 added")
	_, err = os.Stat(filepath.Join(dir, "out", "greeting.txt"))
	require.NoError(t, err, "the debug plugin created the file")

	out, err = runEnv(t, dir, env, "plan")
	require.NoError(t, err, out)
	assert.Contains(t, out, "No changes", "the plugin outlived the previous command")
	out, err = runEnv(t, dir, env, "providers")
	require.NoError(t, err, out)
	assert.Contains(t, out, "PICKLR_REATTACH_PROVIDERS")
	out, err = runEnv(t, dir, env, "destroy", "--auto-approve")
	require.NoError(t, err, out)

	out, err = runEnv(t, dir, []string{"PICKLR_REATTACH_PROVIDERS={bad"}, "plan")
	require.Error(t, err)
	assert.Contains(t, out, "PICKLR_REATTACH_PROVIDERS")
}

// A plugin that dies mid-command is reported by path and RPC, with the
// last lines it wrote to stderr (here, its panic).
func TestProviderPluginCrash(t *testing.T) {
	plugins := t.TempDir()
	build := exec.Command("go", "build", "-o", filepath.Join(plugins, "picklr-provider-crash"+filepath.Ext(picklrBin)), "./testdata/crashplugin")
	built, err := build.CombinedOutput()
	require.NoError(t, err, string(built))

	dir := t.TempDir()
	writeConfig(t, dir, crashConfig)
	env := []string{"PICKLR_PLUGIN_PATH=" + plugins, "PICKLR_PLUGIN_LOCK=off"}
	out, err := runEnv(t, dir, env, "init")
	require.NoError(t, err, out)
	out, err = runEnv(t, dir, env, "apply", "--auto-approve")
	require.Error(t, err)
	assert.Contains(t, out, "picklr-provider-crash exited unexpectedly during Apply")
	assert.Contains(t, out, "panic: crashplugin: deliberate crash")
}

// A plugin that can't start is explained: not a plugin at all, exited
// early (with its stderr), or speaking another plugin protocol version.
func TestProviderPluginHandshakeErrors(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses shell scripts as plugins")
	}
	cases := []struct{ script, want string }{
		{"echo hello", `is not a Picklr provider plugin: it printed "hello"`},
		{"echo 'missing setting' >&2; exit 3", "exited before it started; the last lines it wrote to stderr:\n    missing setting"},
		{"echo '1|7|unix|/tmp/none|grpc'; sleep 2", "speaks Picklr plugin protocol 7, but this Picklr speaks 1"},
	}
	for _, c := range cases {
		plugins := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(plugins, "picklr-provider-crash"), []byte("#!/bin/sh\n"+c.script+"\n"), 0o755))
		dir := t.TempDir()
		writeConfig(t, dir, crashConfig)
		env := []string{"PICKLR_PLUGIN_PATH=" + plugins, "PICKLR_PLUGIN_LOCK=off"}
		out, err := runEnv(t, dir, env, "plan")
		require.Error(t, err, c.script)
		assert.Contains(t, out, c.want, c.script)
		assert.NotContains(t, out, "compiled for this architecture", "go-plugin's general advice is replaced")
	}
}

// crashConfig uses one resource of provider "crash".
const crashConfig = `amends "picklr:/Config.pkl"
import "picklr:/Resource.pkl" as Core

local class Thing extends Core.Resource {
  provider = "crash"
  resourceType = "crash_thing"
}

resources { new Thing { name = "boom" } }
`

// state replace-provider moves resources and their recorded settings to
// another provider name, which destroy then uses.
func TestStateReplaceProvider(t *testing.T) {
	dir := t.TempDir()
	copyPluginExample(t, dir)
	// The same plugin under a second name, as if it had been renamed.
	plugins := t.TempDir()
	exe := filepath.Ext(picklrBin)
	data, err := os.ReadFile(filepath.Join(pluginDir, "picklr-provider-file"+exe))
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(plugins, "picklr-provider-files"+exe), data, 0o755))
	env := []string{"PICKLR_PLUGIN_PATH=" + pluginDir + string(os.PathListSeparator) + plugins, "PICKLR_PLUGIN_LOCK=off"}
	runP := func(args ...string) string {
		t.Helper()
		out, err := runEnv(t, dir, env, args...)
		require.NoError(t, err, "picklr %s:\n%s", strings.Join(args, " "), out)
		return out
	}
	runP("init")
	runP("apply", "--auto-approve")

	out := runP("state", "replace-provider", "file", "files", "--dry-run")
	assert.Contains(t, out, "Would change the provider of 2 resource(s) and 0 data source(s) from file to files")
	assert.Contains(t, out, "file.greeting")
	assert.Contains(t, out, "move the provider settings")
	assert.Contains(t, runP("state", "show", "file.greeting", "--json"), `"provider": "file"`, "dry run changed nothing")

	_, err = runEnv(t, dir, env, "state", "replace-provider", "file", "files", "--json")
	require.Error(t, err, "--json needs --auto-approve")
	out, err = runEnv(t, dir, env, "state", "replace-provider", "nope", "files", "--auto-approve")
	require.Error(t, err)
	assert.Contains(t, out, "nothing in state uses provider nope")

	out = runP("state", "replace-provider", "file", "files", "--auto-approve", "--json")
	var res struct {
		Resources     []string `json:"resources"`
		SettingsMoved bool     `json:"settings_moved"`
		Serial        int      `json:"serial"`
	}
	require.NoError(t, json.Unmarshal([]byte(out), &res), out)
	assert.Len(t, res.Resources, 2)
	assert.True(t, res.SettingsMoved)
	assert.Contains(t, runP("state", "show", "file.greeting", "--json"), `"provider": "files"`)

	// destroy works from state: it runs the "files" plugin with the moved
	// settings (the root directory), so the files go.
	// Only the renamed plugin is available now.
	out, err = runEnv(t, dir, []string{"PICKLR_PLUGIN_PATH=" + plugins, "PICKLR_PLUGIN_LOCK=off"}, "destroy", "--auto-approve")
	require.NoError(t, err, out)
	_, err = os.Stat(filepath.Join(dir, "out", "greeting.txt"))
	assert.True(t, os.IsNotExist(err), "destroy removed the file through the renamed provider")
}

// requiredProviders is validated, and picklr providers shows each entry's
// source and that it isn't installed yet.
func TestRequiredProvidersDeclared(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, `amends "picklr:/Config.pkl"
import "picklr:/null/Resource.pkl" as Null

requiredProviders {
  ["file"] {
    source = "https://example.com/picklr-provider-file_{os}_{arch}.tar.gz"
    checksums { ["linux_amd64"] = "`+strings.Repeat("ab", 32)+`" }
  }
}

resources { new Null.Resource { name = "a" } }
`)
	mustRun(t, dir, "validate")
	out := mustRun(t, dir, "providers")
	assert.Contains(t, out, "file (not installed: run 'picklr providers install')")
	assert.Contains(t, out, "  source: https://example.com/picklr-provider-file_{os}_{arch}.tar.gz")
	js := mustRun(t, dir, "providers", "--json")
	assert.Contains(t, js, `"linux_amd64": "abab`)

	for body, want := range map[string]string{
		`["aws"] { source = "https://example.com/x" }`:                                                 "aws is compiled into Picklr",
		`["file"] { source = "" }`:                                                                     "isEmpty",
		`["file"] { source = "x"; checksums { ["linux_amd64"] = "nothex" } }`:                          "[0-9a-f]{64}",
		`["file"] { source = "x"; checksums { ["Linux-AMD64"] = "` + strings.Repeat("a", 64) + `" } }`: "[a-z0-9]+_[a-z0-9]+",
	} {
		writeConfig(t, dir, `amends "picklr:/Config.pkl"
requiredProviders { `+body+` }
`)
		out, err := run(t, dir, "validate")
		require.Error(t, err, body)
		assert.Contains(t, out, want, body)
	}
}
