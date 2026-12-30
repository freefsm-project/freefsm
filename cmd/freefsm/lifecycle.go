package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

const shutdownBound = 30 * time.Second

// The signal consumer owns the process exit, not a server or worker defer.
// A stuck handler, restore, pool close or application logger cannot prevent it
// from observing the deadline or the second signal.
func main() {
	signals := make(chan os.Signal, 2)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM)
	os.Exit(supervise(signals, shutdownBound, run, terminalDiagnostic))
}

type processPhase struct {
	value   atomic.Value
	logger  atomic.Pointer[slog.Logger]
	logFile atomic.Pointer[os.File]
}

func (p *processPhase) set(phase string) { p.value.Store(phase) }

func (p *processPhase) log(message string, args ...any) {
	logger := p.logger.Load()
	if logger == nil {
		// A signal can arrive before the CLI has selected the service's
		// pipe policy or opened its configured diagnostic outputs.
		return
	}
	logger.Info(message, args...)
}

func supervise(signals <-chan os.Signal, bound time.Duration, work func(context.Context, *processPhase) error, terminal func(string, string, int)) int {
	ctx, cancel := context.WithCancel(context.Background())
	phase := new(processPhase)
	phase.set("startup")
	done := make(chan int, 1)
	go func() {
		err := work(ctx, phase)
		if err != nil {
			if phase.logger.Load() == nil {
				slog.Error("freefsm stopped", "error", err)
			}
			done <- 1
			return
		}
		done <- 0
	}()
	select {
	case code := <-done:
		cancel()
		return code
	case <-signals:
	}
	// The bound is measured to process exit. A timer firing at the very end
	// would spend the whole bound before even starting the diagnostic and exit.
	// Keep the final fraction for those operations, inside the same budget.
	exitReserve := bound / 100
	workDeadline := time.Now().Add(bound - exitReserve)
	timer := time.NewTimer(time.Until(workDeadline))
	defer timer.Stop()
	stoppingPhase := phase.value.Load()
	go func() {
		cancel()
		phase.log("shutting down", "phase", stoppingPhase, "bound", bound)
	}()
	outcome, code := "bound_exhausted", 124
	select {
	case sig := <-signals:
		outcome, code = "forced", 128+int(sig.(syscall.Signal))
	case code := <-done:
		if time.Now().Before(workDeadline) {
			return code
		}
	case <-timer.C:
	}
	written := make(chan struct{})
	finalPhase := phase.value.Load().(string)
	go func() {
		// Attempt both independent destinations; neither can strand the
		// supervisor if the filesystem or the service stderr is stuck.
		var logs sync.WaitGroup
		if f := phase.logFile.Load(); f != nil {
			logs.Go(func() { writeTerminalDiagnostic(f, outcome, finalPhase, code) })
		}
		terminal(outcome, finalPhase, code)
		logs.Wait()
		close(written)
	}()
	// Even stderr may be a full pipe or stalled filesystem. Leave the
	// remainder of the reserve for the runtime/kernel to terminate the process.
	select {
	case <-written:
	case <-time.After(min(exitReserve/2, time.Until(workDeadline.Add(exitReserve/2)))):
	}
	return code
}

// Bypass the application logger (which may itself be stuck holding its lock).
// Write one short structured record, best effort, to the service stderr.
func terminalDiagnostic(outcome, phase string, code int) {
	// The exit decision is final, even if a second signal arrived before
	// service/CLI option parsing installed its normal pipe policy.
	signal.Ignore(syscall.SIGPIPE)
	writeTerminalDiagnostic(os.Stderr, outcome, phase, code)
}

func writeTerminalDiagnostic(out io.Writer, outcome, phase string, code int) {
	fmt.Fprintf(out, "level=ERROR msg=shutdown outcome=%s phase=%s exit_code=%d\n", outcome, phase, code)
}

// A service interrupted during startup may stop cleanly after all resources
// are released. A one-shot migration/maintenance command that didn't finish
// must still report failure to its caller.
func serviceResult(ctx context.Context, err error) error {
	if ctx.Err() != nil && cancellationOnly(err) {
		return nil
	}
	return err
}

// errors.Is matches any branch of errors.Join. A cancellation must not hide
// an independent recovery or cleanup failure in another branch.
func cancellationOnly(err error) bool {
	switch e := err.(type) {
	case interface{ Unwrap() []error }:
		causes := e.Unwrap()
		for _, cause := range causes {
			if !cancellationOnly(cause) {
				return false
			}
		}
		return len(causes) != 0
	case interface{ Unwrap() error }:
		return cancellationOnly(e.Unwrap())
	default:
		return errors.Is(err, context.Canceled)
	}
}
