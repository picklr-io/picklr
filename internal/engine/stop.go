package engine

import (
	"context"
	"errors"
)

// ErrInterrupted is returned when a run is asked to stop (Ctrl-C or
// SIGTERM) before it has made every change.
var ErrInterrupted = errors.New("interrupted")

type stopKey struct{}

// WithStop returns ctx carrying stop: once stop is done, an apply starts no
// more changes and returns ErrInterrupted after the ones in progress
// finish. Cancelling ctx itself also cancels the changes in progress.
func WithStop(ctx, stop context.Context) context.Context {
	return context.WithValue(ctx, stopKey{}, stop)
}

// stopErr reports why no further change should start: ctx's own error, or
// ErrInterrupted once the stop context carried by WithStop is done.
func stopErr(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if stop, ok := ctx.Value(stopKey{}).(context.Context); ok && stop.Err() != nil {
		return ErrInterrupted
	}
	return nil
}
