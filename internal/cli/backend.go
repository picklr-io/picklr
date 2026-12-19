package cli

import (
	"context"
	"encoding/json"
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
	return state.Open(settings, wd, currentWorkspace(), evaluator)
}

func backendSettings(ctx context.Context, wd string, evaluator *eval.Evaluator, cfg *ir.Config) (map[string]string, error) {
	if cfg == nil {
		if _, err := os.Stat(filepath.Join(wd, "main.pkl")); err == nil {
			if loaded, err := evaluator.LoadConfig(ctx, "main.pkl", nil); err == nil {
				cfg = loaded
			}
		}
	}
	if cfg != nil {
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
