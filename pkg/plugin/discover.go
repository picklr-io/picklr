package plugin

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

// ExecutableName is the file name of the plugin for provider name.
func ExecutableName(name string) string {
	exe := "picklr-provider-" + name
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	return exe
}

// Discover returns the path of the plugin executable for provider name, or
// "" when there is none. It looks in each of dirs in turn (Picklr passes
// the project's .picklr/plugins, then the PICKLR_PLUGIN_PATH directories),
// then on PATH.
func Discover(name string, dirs []string) string {
	exe := ExecutableName(name)
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		path := filepath.Join(dir, exe)
		if info, err := os.Stat(path); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
			if abs, err := filepath.Abs(path); err == nil {
				return abs
			}
			return path
		}
	}
	if path, err := exec.LookPath(exe); err == nil {
		return path
	}
	return ""
}
