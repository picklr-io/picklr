package cli

import (
	"context"

	"github.com/picklr-io/picklr/internal/engine"
	"github.com/picklr-io/picklr/internal/ir"
	"github.com/picklr-io/picklr/internal/state"
)

// saveAsYouGo makes an apply or destroy write the state after each change
// it completes, with the serial the finished run will have, so a process
// that is killed outright loses only the changes in progress. Writes go on
// after an interrupt cancels ctx.
func saveAsYouGo(ctx context.Context, eng *engine.Engine, backend state.Backend, serial int) {
	ctx = context.WithoutCancel(ctx)
	eng.Checkpoint = func(s *ir.State) error {
		s.Serial = serial
		return backend.Write(ctx, s)
	}
}
