package provider

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/picklr-io/picklr/internal/ir"
	"github.com/picklr-io/picklr/internal/logging"
	"github.com/picklr-io/picklr/pkg/plugin"
	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

// PluginPathEnv lists extra directories (separated like PATH) searched for
// provider plugins after the project's .picklr/plugins.
const PluginPathEnv = "PICKLR_PLUGIN_PATH"

// PluginLockEnv set to "off" skips checking (and recording) plugin
// checksums in the lock file, e.g. while developing a plugin.
const PluginLockEnv = "PICKLR_PLUGIN_LOCK"

// PluginDirs returns the directories searched for provider plugins, before
// PATH: .picklr/plugins in the project directory dir, then each
// PICKLR_PLUGIN_PATH directory.
func PluginDirs(dir string) []string {
	dirs := []string{filepath.Join(dir, ".picklr", "plugins")}
	if v := os.Getenv(PluginPathEnv); v != "" {
		dirs = append(dirs, filepath.SplitList(v)...)
	}
	return dirs
}

// loadPlugin starts the plugin for provider name and registers it.
func (r *Registry) loadPlugin(name string) error {
	c, path, err := startPlugin(ir.BaseProvider(name))
	if err != nil {
		return err
	}
	r.providers[name] = c.Provider
	r.plugins[name] = c
	r.pluginPaths[name] = path
	return nil
}

// Required reports whether the configuration lists provider name in
// requiredProviders, so a missing plugin's error can say to install it. The
// CLI sets it; nil means none are.
var Required func(name string) bool

// startPlugin finds the plugin for provider name, checks it against the
// lock file and starts it. It returns an error naming where it looked when
// there is none.
func startPlugin(name string) (*plugin.Client, string, error) {
	reattach, err := plugin.ReattachConfigs()
	if err != nil {
		return nil, "", err
	}
	if r, ok := reattach[name]; ok {
		logging.Logger().Debug("attaching to provider plugin", "provider", name, "pid", r.Pid, "address", r.Address)
		c, err := plugin.Attach(r, pluginOutput{name: name})
		if err != nil {
			return nil, "", fmt.Errorf("attaching to provider plugin %s (%s): %w", name, plugin.ReattachEnv, err)
		}
		return c, fmt.Sprintf("pid %d (%s)", r.Pid, plugin.ReattachEnv), nil
	}
	dirs := PluginDirs(".") // --chdir has made the project directory current
	path := plugin.Discover(name, dirs)
	required := Required != nil && Required(name)
	if path == "" {
		if required {
			return nil, "", fmt.Errorf("provider %s isn't installed: run 'picklr providers install' (main.pkl lists it in requiredProviders)", name)
		}
		return nil, "", fmt.Errorf("unknown provider: %s (not compiled in, and no %s plugin in %s or on PATH)",
			name, plugin.ExecutableName(name), strings.Join(dirs, ", "))
	}
	if os.Getenv(PluginLockEnv) != "off" {
		recorded, err := checkLock(".", name, path)
		if err != nil {
			if required {
				return nil, "", fmt.Errorf("%w, or 'picklr providers install --upgrade %s' to install the configured one", err, name)
			}
			return nil, "", err
		}
		if recorded {
			fmt.Fprintf(os.Stderr, "Recorded the checksum of provider plugin %s in %s.\n", path, LockFile)
		}
	}
	logging.Logger().Debug("starting provider plugin", "provider", name, "path", path)
	c, err := plugin.Start(path, pluginOutput{name: name})
	if err != nil {
		return nil, "", err // plugin.Start names the plugin
	}
	return c, path, nil
}

// PluginSchema returns the Pkl schema the plugin for provider name serves,
// starting the plugin for the call. Compiled-in providers have no plugin
// schema: their schemas are embedded under picklr:/.
func PluginSchema(name string) (string, error) {
	for _, b := range Builtin() {
		if b == name {
			return "", fmt.Errorf("provider %s is compiled in: import its schemas from picklr:/%s/", name, name)
		}
	}
	c, _, err := startPlugin(name)
	if err != nil {
		return "", err
	}
	defer c.Kill()
	resp, err := c.Provider.GetSchema(context.Background(), &pb.GetSchemaRequest{})
	if err != nil {
		return "", fmt.Errorf("provider plugin %s: GetSchema: %w", name, err)
	}
	return resp.GetPklSchema(), nil
}

// PluginPath returns the executable a loaded provider runs from, or "" for
// a compiled-in provider.
func (r *Registry) PluginPath(name string) string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.pluginPaths[name]
}

// Close stops the provider plugins the registry started.
func (r *Registry) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for name, c := range r.plugins {
		c.Kill()
		delete(r.plugins, name)
		delete(r.providers, name)
	}
}

// pluginOutput logs what a plugin and go-plugin write, line by line, at
// debug level.
type pluginOutput struct{ name string }

func (o pluginOutput) Write(p []byte) (int, error) {
	for _, line := range strings.Split(strings.TrimRight(string(p), "\n"), "\n") {
		if line != "" {
			logging.Logger().Debug("provider plugin", "provider", o.name, "output", line)
		}
	}
	return len(p), nil
}
