package state

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/picklr-io/picklr/internal/eval"
)

// DefaultLocalPath is where state lives, relative to the configuration's
// directory, when no backend is configured.
const DefaultLocalPath = ".picklr/state.pkl"

// Open returns the state store selected by settings, the string mapping the
// configuration's `backend` derives (`stateBackend` in Config.pkl). Empty
// settings mean the local file. dir is the configuration's directory, which
// relative local paths resolve against. Workspaces other than "default" get
// their own state: the file or key gains a ".<workspace>" suffix before its
// extension.
func Open(settings map[string]string, dir, workspace string, evaluator *eval.Evaluator) (Backend, error) {
	cfg := make(map[string]string, len(settings))
	for k, v := range settings {
		cfg[k] = v
	}

	switch typ := cfg["type"]; typ {
	case "", "local":
		path := cfg["path"]
		if path == "" {
			path = DefaultLocalPath
		}
		path = WorkspaceKey(path, workspace)
		if !filepath.IsAbs(path) {
			path = filepath.Join(dir, path)
		}
		return NewManager(path, evaluator), nil
	case "s3":
		key := cfg["key"]
		if key == "" {
			key = "picklr/state.pkl"
		}
		cfg["key"] = WorkspaceKey(key, workspace)
	case "gcs":
		key := cfg["key"]
		if key == "" {
			key = strings.TrimSuffix(orDefault(cfg["prefix"], "picklr"), "/") + "/state.pkl"
		}
		cfg["key"] = WorkspaceKey(key, workspace)
	case "http":
		if workspace != "" && workspace != "default" {
			return nil, fmt.Errorf("the http backend has one state per address; workspaces are not supported (current workspace %q)", workspace)
		}
	}

	return NewBackend(&BackendConfig{Type: cfg["type"], Config: cfg}, evaluator)
}

// WorkspaceKey returns the state path or key for a workspace:
// "picklr/state.pkl" stays as it is for the default workspace and becomes
// "picklr/state.dev.pkl" for "dev".
func WorkspaceKey(key, workspace string) string {
	if workspace == "" || workspace == "default" {
		return key
	}
	ext := filepath.Ext(key)
	return strings.TrimSuffix(key, ext) + "." + workspace + ext
}
