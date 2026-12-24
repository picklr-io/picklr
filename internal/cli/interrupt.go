package cli

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/picklr-io/picklr/internal/engine"
)

// interruptContext returns the context commands run with. The first SIGINT
// or SIGTERM asks a running apply or destroy to stop gracefully (no new
// changes; those in progress finish, state is written and the lock
// released). A second one cancels the context, stopping changes in
// progress too. After that the default handling returns, so a third ends
// the process at once.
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
