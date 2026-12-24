package cli

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"sync/atomic"
	"syscall"

	"github.com/picklr-io/picklr/internal/engine"
)

// changing is set while an apply or destroy is making changes (see
// makingChanges), when an interrupt stops gracefully instead of at once.
var changing atomic.Bool

// makingChanges marks an apply or destroy as changing infrastructure until
// the returned function is called.
func makingChanges() func() {
	changing.Store(true)
	return func() { changing.Store(false) }
}

// interruptContext returns the context commands run with. While an apply or
// destroy is making changes, the first SIGINT or SIGTERM asks it to stop
// gracefully (no new changes; those in progress finish, state is written
// and the lock released) and a second cancels the context, stopping changes
// in progress too. At any other time (planning, refreshing, waiting for the
// lock) the first one cancels the context at once. After that the default
// handling returns, so another ends the process.
func interruptContext() (context.Context, func()) {
	ctx, cancel := context.WithCancel(context.Background())
	stop, requestStop := context.WithCancel(context.Background())
	signals := make(chan os.Signal, 2)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	done := make(chan struct{})
	go func() {
		select {
		case <-signals:
		case <-done:
			return
		}
		if !changing.Load() {
			fmt.Fprintln(os.Stderr, "\nInterrupted.")
			signal.Stop(signals)
			cancel()
			return
		}
		fmt.Fprintln(os.Stderr, "\nInterrupt received: finishing the changes in progress, then saving state. Press Ctrl-C again to stop them now.")
		requestStop()
		select {
		case <-signals:
		case <-done:
			return
		}
		fmt.Fprintln(os.Stderr, "\nSecond interrupt: cancelling the changes in progress. Their results may not be recorded in state.")
		signal.Stop(signals)
		cancel()
	}()
	return engine.WithStop(ctx, stop), func() {
		signal.Stop(signals)
		close(done)
		cancel()
		requestStop()
	}
}
