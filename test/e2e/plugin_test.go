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
