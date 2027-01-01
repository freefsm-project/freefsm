package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/freefsm-project/freefsm/internal/authorization"
	"github.com/freefsm-project/freefsm/internal/delivery"
	"github.com/freefsm-project/freefsm/internal/exports"
	"github.com/freefsm-project/freefsm/internal/instancecontrol"
	"github.com/freefsm-project/freefsm/internal/services"
)

func TestShutdownOutcomes(t *testing.T) {
	for _, tc := range []struct {
		name   string
		second os.Signal
		want   int
	}{
		{name: "clean"},
		{name: "bound_exhausted", want: 124},
		{name: "forced", second: syscall.SIGINT, want: 130},
		{name: "forced", second: syscall.SIGTERM, want: 143},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				signals := make(chan os.Signal, 2)
				release := make(chan struct{})
				result := make(chan int, 1)
				var outcome string
				go func() {
					result <- supervise(signals, shutdownBound, func(ctx context.Context, phase *processPhase) error {
						phase.set("serving")
						<-ctx.Done()
						phase.set("cleanup")
						<-release
						return nil
					}, func(reason, phase string, code int) {
						outcome = reason
						if phase != "cleanup" || code != tc.want {
							t.Errorf("phase=%s exit_code=%d", phase, code)
						}
					})
				}()
				synctest.Wait()
				start := time.Now()
				signals <- syscall.SIGTERM
				synctest.Wait()
				if tc.second != nil {
					signals <- tc.second
				}
				if tc.want == 0 {
					close(release)
				} else {
					defer close(release)
				}
				if got := <-result; got != tc.want {
					t.Fatalf("status=%d, want %d", got, tc.want)
				}
				if tc.want != 0 && outcome != tc.name {
					t.Fatalf("outcome=%q, want %q", outcome, tc.name)
				}
				elapsed := time.Since(start)
				if elapsed >= shutdownBound || (tc.want == 124) != (elapsed > 0) {
					t.Fatalf("status=%d after %v (bound %v)", tc.want, elapsed, shutdownBound)
				}
			})
		})
	}
}

func TestShutdownBoundIncludesStalledDiagnostic(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		signals := make(chan os.Signal, 2)
		release := make(chan struct{})
		defer close(release)
		signals <- syscall.SIGTERM
		start := time.Now()
		code := supervise(signals, shutdownBound, func(context.Context, *processPhase) error {
			<-release
			return nil
		}, func(string, string, int) { <-release })
		if code != 124 || time.Since(start) >= shutdownBound {
			t.Fatalf("stalled terminal diagnostic: exit=%d elapsed=%v", code, time.Since(start))
		}
	})
}

func TestShutdownClosesAllHTTPAdmission(t *testing.T) {
	ctx, stop := context.WithCancel(context.Background())
	stop()
	forbidden := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Fatal("reached stopped application") })
	handler := newApplicationHandler(forbidden, forbidden, instanceRoutes{backup: forbidden, lifetime: ctx})
	for _, path := range []string{"/api/v1/pairings", "/", "/settings/backup", "/settings/backup/restore"} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("POST", path, nil))
		if w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") == "" {
			t.Fatalf("%s: code=%d headers=%v", path, w.Code, w.Header())
		}
	}
}

func TestShutdownDuringConnectionRefreshStopsHTTPDispatch(t *testing.T) {
	for _, path := range []string{"/api/v1/pairings", "/settings"} {
		t.Run(path, func(t *testing.T) {
			control, err := instancecontrol.New(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			bootstrapRouteAdmission(t, control)
			lifetime, stop := context.WithCancel(t.Context())
			defer stop()
			forbidden := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
				t.Error("request reached application after shutdown began")
			})
			handler := newApplicationHandler(forbidden, forbidden, instanceRoutes{
				control:  control,
				lifetime: lifetime,
				refresh: func() error {
					stop()
					return nil
				},
			})
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, httptest.NewRequestWithContext(lifetime, http.MethodGet, path, nil))
			if lifetime.Err() == nil {
				t.Fatal("request did not reach connection refresh")
			}
			if w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") != "5" {
				t.Fatalf("status=%d headers=%v", w.Code, w.Header())
			}
		})
	}
}

func TestShutdownInterruptsStalledUpload(t *testing.T) {
	lifetime, stop := context.WithCancel(t.Context())
	defer stop()
	entered := make(chan struct{})
	finished := make(chan error, 1)
	upload := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		_, err := io.Copy(io.Discard, r.Body)
		finished <- err
	})
	handler := newApplicationHandler(http.NotFoundHandler(), http.NotFoundHandler(), instanceRoutes{backup: upload, lifetime: lifetime})
	server := httptest.NewUnstartedServer(handler)
	server.Listener = serviceListener{Listener: server.Listener, lifetime: lifetime}
	server.Config.BaseContext = func(net.Listener) context.Context { return lifetime }
	server.Start()
	defer server.Close()
	timeout, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(timeout, "tcp", server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := io.WriteString(conn, "POST /settings/backup/upload HTTP/1.1\r\nHost: localhost\r\nContent-Length: 4096\r\n\r\nx"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-timeout.Done():
		t.Fatal("upload did not start")
	}
	stop()
	select {
	case err := <-finished:
		if err == nil {
			t.Fatal("partial upload reported a complete read")
		}
	case <-timeout.Done():
		t.Fatal("shutdown did not interrupt upload")
	}
}

func TestShutdownPreservesJoinedFailure(t *testing.T) {
	failure := errors.New("cleanup failed")
	for _, tc := range []struct {
		name    string
		cleanup error
		want    int
	}{
		{name: "cancellation alone"},
		{name: "joined cleanup failure", cleanup: failure, want: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				signals := make(chan os.Signal, 1)
				signals <- syscall.SIGTERM
				code := supervise(signals, shutdownBound, func(ctx context.Context, phase *processPhase) error {
					phase.logger.Store(slog.New(slog.DiscardHandler))
					<-ctx.Done()
					err := ctx.Err()
					if tc.cleanup != nil {
						err = errors.Join(err, tc.cleanup)
					}
					result := serviceResult(ctx, fmt.Errorf("startup: %w", err))
					if !errors.Is(result, tc.cleanup) {
						t.Errorf("service result=%v, want %v", result, tc.cleanup)
					}
					return result
				}, func(reason, phase string, code int) {
					t.Errorf("unexpected %s during %s: %d", reason, phase, code)
				})
				if code != tc.want {
					t.Fatalf("status=%d, want %d", code, tc.want)
				}
			})
		})
	}
}

func shutdownWorkers(control *instancecontrol.Control, refresh func() error) map[string]func(context.Context) error {
	mail := services.NewControlledEmailService(nil, control)
	documents := delivery.New(nil, "")
	documents.SetInstanceControl(control)
	documents.SetBeforeWork(refresh)
	worker := &delivery.Worker{Service: documents}
	// Nil pools make a claim reaching the DB a test failure instead of relying
	// on timing observations about the absence of rows after stop.
	return map[string]func(context.Context) error{
		"delivery":      worker.Run,
		"export":        func(ctx context.Context) error { return exports.Product(nil).Run(ctx, control, refresh) },
		"lease billing": func(ctx context.Context) error { return authorization.New(nil).RunLeaseBilling(ctx, control, refresh) },
		"recovery dispatch": func(ctx context.Context) error {
			return services.NewPasswordResetService(nil).RunDispatch(ctx, mail, refresh)
		},
	}
}

func TestShutdownStopsWorkerClaims(t *testing.T) {
	ctx, stop := context.WithCancel(t.Context())
	stop()
	control, err := instancecontrol.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	refresh := func() error { t.Fatal("stopped worker entered a new claim"); return nil }
	for name, run := range shutdownWorkers(control, refresh) {
		if err := run(ctx); !errors.Is(err, context.Canceled) {
			t.Errorf("%s: got %v, want cancellation", name, err)
		}
	}
}

func TestShutdownReleasesWorkerAdmission(t *testing.T) {
	control, err := instancecontrol.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	bootstrapRouteAdmission(t, control)
	synctest.Test(t, func(t *testing.T) {
		// Refresh has no context and can succeed after shutdown starts.
		for _, refreshErr := range []error{context.Canceled, nil} {
			var stop context.CancelFunc
			calls := 0
			refresh := func() error {
				calls++
				stop() // Already admitted, before the first database claim.
				return refreshErr
			}
			for name, run := range shutdownWorkers(control, refresh) {
				ctx, cancel := context.WithTimeout(t.Context(), shutdownBound)
				stop = cancel
				calls = 0
				err := run(ctx)
				cancel()
				if calls != 1 || !errors.Is(err, context.Canceled) {
					t.Fatalf("%s: refresh result %v, calls=%d, worker error=%v; want one refresh and cancellation", name, refreshErr, calls, err)
				}
			}
		}
		ctx, cancel := context.WithTimeout(t.Context(), shutdownBound)
		defer cancel()
		release, err := control.Maintenance(ctx)
		if err != nil {
			t.Fatalf("cannot drain admission after workers stopped: %v", err)
		}
		release()
	})
}

func admissionClosed(state string) bool {
	var marker struct{ Decision string }
	data, err := os.ReadFile(filepath.Join(state, "maintenance"))
	return err == nil && json.Unmarshal(data, &marker) == nil && marker.Decision == "closed"
}

// Exercise the real service startup under an admitted operation. Recovery
// persists its maintenance marker before waiting; cancellation must retain that
// gate and release the operation lock, without starting migrations or workers.
func TestShutdownDuringStartupRecovery(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	state := filepath.Join(root, "state")
	t.Setenv("FREEFSM_STATE_DIR", state)
	t.Setenv("FREEFSM_UPLOAD_DIR", filepath.Join(root, "uploads"))
	t.Setenv("FREEFSM_SESSION_SECRET", "test-session")
	t.Setenv("FREEFSM_SETUP_TOKEN", "test-setup")
	control, err := instancecontrol.New(state)
	if err != nil {
		t.Fatal(err)
	}
	bootstrapRouteAdmission(t, control)
	_, release, err := control.Enter(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	flags, args, logger := flag.CommandLine, os.Args, slog.Default()
	t.Cleanup(func() { flag.CommandLine, os.Args = flags, args; slog.SetDefault(logger) })
	if !signal.Ignored(syscall.SIGPIPE) {
		t.Cleanup(func() { signal.Reset(syscall.SIGPIPE) })
	}
	flag.CommandLine, os.Args = flag.NewFlagSet("service", flag.ContinueOnError), []string{"freefsm"}
	synctest.Test(t, func(t *testing.T) {
		signals := make(chan os.Signal, 2)
		result := make(chan int, 1)
		go func() {
			result <- supervise(signals, shutdownBound, run, func(reason, phase string, code int) {
				t.Errorf("unexpected %s during %s: %d", reason, phase, code)
			})
		}()
		synctest.Wait()
		if !admissionClosed(state) {
			t.Error("recovery did not reach maintenance drain")
		}
		signals <- syscall.SIGINT
		if code := <-result; code != 0 {
			t.Errorf("shutdown during recovery: status=%d", code)
		}
		if !admissionClosed(state) {
			t.Error("interrupted recovery cleared maintenance")
		}
		unlock, err := control.OperationLock()
		if err != nil {
			t.Fatalf("interrupted recovery leaked operation lock: %v", err)
		}
		unlock()
		restart, err := control.ServiceLock()
		if err != nil {
			t.Fatalf("interrupted recovery blocked service restart: %v", err)
		}
		restart()
	})
}
