package provider

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/picklr-io/picklr/internal/logging"
	"github.com/picklr-io/picklr/pkg/plugin"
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

// loadPlugin starts the plugin for provider name. It returns an error
// naming where it looked when there is none.
func (r *Registry) loadPlugin(name string) error {
	dirs := PluginDirs(".") // --chdir has made the project directory current
	var err error
	path := plugin.Discover(name, dirs)
	if path == "" {
		return fmt.Errorf("unknown provider: %s (not compiled in, and no %s plugin in %s or on PATH)",
			name, plugin.ExecutableName(name), strings.Join(dirs, ", "))
	}
	recorded := false
	if os.Getenv(PluginLockEnv) != "off" {
		if recorded, err = checkLock(".", name, path); err != nil {
			return err
		}
	}
	if recorded {
		fmt.Fprintf(os.Stderr, "Recorded the checksum of provider plugin %s in %s.\n", path, LockFile)
	}
	logging.Logger().Debug("starting provider plugin", "provider", name, "path", path)
	c, err := plugin.Start(path, pluginOutput{name: name})
	if err != nil {
		return fmt.Errorf("starting provider plugin %s: %w", path, err)
	}
	r.providers[name] = c.Provider
	r.plugins[name] = c
	r.pluginPaths[name] = path
	return nil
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
