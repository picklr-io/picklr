package cli

import (
	"context"
	"fmt"

	"github.com/picklr-io/picklr/internal/engine"
	"github.com/picklr-io/picklr/internal/eval"
	"github.com/picklr-io/picklr/internal/ir"
	"github.com/picklr-io/picklr/internal/state"
)

// remoteStateReader opens the backends picklr_remote_state data sources
// name, with local paths relative to the configuration's directory, and
// reads their state without locking it.
func remoteStateReader(wd string, evaluator *eval.Evaluator) engine.RemoteStateReader {
	return func(ctx context.Context, settings map[string]string, workspace string) (*ir.State, error) {
		b, err := state.Open(settings, wd, workspace, evaluator)
		if err != nil {
			return nil, fmt.Errorf("opening the state backend: %w", err)
		}
		st, err := b.Read(ctx)
		if err != nil {
			return nil, fmt.Errorf("reading state: %w", err)
		}
		return st, nil
	}
}
