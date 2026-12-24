package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"

	"github.com/picklr-io/picklr/internal/eval"
	"github.com/picklr-io/picklr/internal/ir"
	"github.com/picklr-io/picklr/internal/state"
)

// backendRecordFile, under .picklr/, remembers the backend the configuration
// last declared, so commands still find remote state when the configuration
// can't be evaluated.
const backendRecordFile = "backend.json"

// openState returns the state store for the configuration in wd.
//
// cfg is the configuration when the command has already evaluated it; its
// backend is used and recorded. Otherwise the configuration's default entry
// point (main.pkl) is evaluated for its backend, falling back to the recorded
// one when that fails or there is no configuration.
func openState(ctx context.Context, wd string, evaluator *eval.Evaluator, cfg *ir.Config) (state.Backend, error) {
	settings, err := backendSettings(ctx, wd, evaluator, cfg)
	if err != nil {
		return nil, err
	}
	b, err := state.Open(settings, wd, currentWorkspace(), evaluator)
	if err != nil {
		return nil, err
	}
	return auditedBackend{backedUpBackend{b, backupDir(wd, currentWorkspace()), evaluator}}, nil
}

func backendSettings(ctx context.Context, wd string, evaluator *eval.Evaluator, cfg *ir.Config) (map[string]string, error) {
	if cfg == nil {
		if _, err := os.Stat(filepath.Join(wd, "main.pkl")); err == nil {
			loaded, err := evaluator.LoadConfig(ctx, "main.pkl", externalProps)
			if errors.Is(err, eval.ErrUnsupportedVersion) {
				// Refuse rather than let an unsupported Picklr write state.
				return nil, err
			}
			if err == nil {
				cfg = loaded
			}
		}
	}
	if cfg != nil {
		if err := checkBackendChange(ctx, wd, evaluator, cfg.StateBackend); err != nil {
			return nil, err
		}
		if err := recordBackend(wd, cfg.StateBackend); err != nil {
			return nil, err
		}
		return cfg.StateBackend, nil
	}
	return readBackendRecord(wd)
}

func backendRecordPath(wd string) string {
	return filepath.Join(wd, picklrDir(), backendRecordFile)
}

// recordBackend saves the configuration's backend settings, removing the
// record when state is local. The record can hold credentials (an HTTP
// password), so only the owner can read it.
func recordBackend(wd string, settings map[string]string) error {
	path := backendRecordPath(wd)
	if isLocalBackend(settings) {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("failed to remove backend record: %w", err)
		}
		return nil
	}
	if existing, err := readBackendRecord(wd); err == nil && maps.Equal(existing, settings) {
		return nil
	}
	data, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to encode backend record: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("failed to create %s: %w", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, append(data, '\n'), 0o600); err != nil {
		return fmt.Errorf("failed to write backend record: %w", err)
	}
	return nil
}

func readBackendRecord(wd string) (map[string]string, error) {
	data, err := os.ReadFile(backendRecordPath(wd))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to read backend record: %w", err)
	}
	var settings map[string]string
	if err := json.Unmarshal(data, &settings); err != nil {
		return nil, fmt.Errorf("failed to parse %s: %w", backendRecordPath(wd), err)
	}
	return settings, nil
}

func isLocalBackend(settings map[string]string) bool {
	if len(settings) == 0 {
		return true
	}
	t := settings["type"]
	return (t == "" || t == "local") && (settings["path"] == "" || settings["path"] == state.DefaultLocalPath)
}

// sameBackend reports whether two backend settings name the same state
// location; nil means the default local file. Settings that only change how
// the state is reached (credentials, locking, encryption, retries, TLS)
// don't make it another backend.
func sameBackend(a, b map[string]string) bool {
	if isLocalBackend(a) && isLocalBackend(b) {
		return true
	}
	return maps.Equal(backendLocation(a), backendLocation(b))
}

// backendLocationKeys are the settings that say where each backend type
// keeps state.
var backendLocationKeys = map[string][]string{
	"s3":    {"bucket", "key", "endpoint"},
	"gcs":   {"bucket", "prefix", "endpoint"},
	"http":  {"address"},
	"local": {"path"},
}

// backendLocation is the part of a backend's settings that names where its
// state lives.
func backendLocation(settings map[string]string) map[string]string {
	t := settings["type"]
	if t == "" {
		t = "local"
	}
	keys, ok := backendLocationKeys[t]
	if !ok {
		return settings
	}
	loc := map[string]string{"type": t}
	for _, k := range keys {
		loc[k] = settings[k]
	}
	return loc
}

// describeBackend names a backend's state location for messages, without
// credentials.
func describeBackend(settings map[string]string) string {
	switch settings["type"] {
	case "s3":
		return fmt.Sprintf("s3://%s/%s", settings["bucket"], settings["key"])
	case "gcs":
		return fmt.Sprintf("gs://%s/%s", settings["bucket"], settings["prefix"])
	case "http":
		return settings["address"]
	default:
		if p := settings["path"]; p != "" {
			return p
		}
		return state.DefaultLocalPath
	}
}

// errBackendChanged stops commands from silently starting over with the new
// backend's (usually empty) state when the configuration's backend changes
// while the previous one still holds resources.
type errBackendChanged struct {
	from, to  string
	resources int
}

func (e *errBackendChanged) Error() string {
	return fmt.Sprintf("the state backend changed from %s to %s, but %s still holds %d resource(s).\n"+
		"Run `picklr state migrate` to copy that state to the new backend, or change the backend back", e.from, e.to, e.from, e.resources)
}

// checkBackendChange compares the configured backend with the one state was
// last kept in (the record, or the local file when there is none).
func checkBackendChange(ctx context.Context, wd string, evaluator *eval.Evaluator, next map[string]string) error {
	prev, err := readBackendRecord(wd)
	if err != nil {
		return err
	}
	if sameBackend(prev, next) {
		return nil
	}
	old, err := state.Open(prev, wd, currentWorkspace(), evaluator)
	if err != nil {
		return fmt.Errorf("the state backend changed from %s to %s, and the previous one can't be opened to check for state: %w",
			describeBackend(prev), describeBackend(next), err)
	}
	st, err := old.Read(ctx)
	if err != nil {
		return fmt.Errorf("the state backend changed from %s to %s, and the previous state can't be read: %w",
			describeBackend(prev), describeBackend(next), err)
	}
	if len(st.Resources) == 0 {
		return nil
	}
	return &errBackendChanged{from: describeBackend(prev), to: describeBackend(next), resources: len(st.Resources)}
}
