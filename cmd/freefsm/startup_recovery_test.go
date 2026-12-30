package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/freefsm-project/freefsm/internal/backup"
	"github.com/freefsm-project/freefsm/internal/config"
	"github.com/freefsm-project/freefsm/internal/instancecontrol"
)

func TestRunRejectsInvalidMaintenanceActionsBeforeConfig(t *testing.T) {
	const upgradeError = "select exactly one upgrade review action"
	const credentialError = "select a credentials operation exactly once"
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"unknown-upgrade", []string{"-upgrade-review", "private-canary"}, upgradeError},
		{"empty-upgrade", []string{"-upgrade-review="}, upgradeError},
		{"repeated-upgrade", []string{"-upgrade-review=review", "-upgrade-review=cutover"}, upgradeError},
		{"unknown-credentials", []string{"-credentials=private-canary"}, "use -credentials inventory, migrate, rotate, or verify-active"},
		{"empty-credentials", []string{"-credentials="}, credentialError},
		{"repeated-credentials", []string{"-credentials", "inventory", "-credentials", "rotate"}, credentialError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			t.Chdir(root)
			t.Setenv("FREEFSM_STATE_DIR", filepath.Join(root, "state"))
			t.Setenv("FREEFSM_UPLOAD_DIR", filepath.Join(root, "uploads"))
			t.Setenv("FREEFSM_LOG_FILE", filepath.Join(root, "service.log"))
			flags, args, logger := flag.CommandLine, os.Args, slog.Default()
			t.Cleanup(func() {
				flag.CommandLine, os.Args = flags, args
				slog.SetDefault(logger)
			})
			var output bytes.Buffer
			flag.CommandLine = flag.NewFlagSet("freefsm", flag.ContinueOnError)
			flag.CommandLine.SetOutput(&output)
			os.Args = append([]string{"freefsm", "-config", filepath.Join(root, "missing.conf")}, tc.args...)
			phase := new(processPhase)
			err := run(t.Context(), phase)
			if err == nil || err.Error() != tc.want || output.Len() != 0 {
				t.Fatalf("expected safe action error, got %v, flag output %q", err, output.String())
			}
			if phase.logger.Load() != nil || slog.Default() != logger {
				t.Fatal("invalid action initialized logging")
			}
			if entries, err := os.ReadDir(root); err != nil || len(entries) != 0 {
				t.Fatalf("expected untouched installation: %v, %v", entries, err)
			}
		})
	}
}

func TestMigrationCommandsRequireServiceLock(t *testing.T) {
	flags, args, logger := flag.CommandLine, os.Args, slog.Default()
	t.Cleanup(func() {
		flag.CommandLine, os.Args = flags, args
		slog.SetDefault(logger)
	})
	root := t.TempDir()
	t.Chdir(root)
	state, uploads := filepath.Join(root, "state"), filepath.Join(root, "uploads")
	t.Setenv("FREEFSM_STATE_DIR", state)
	t.Setenv("FREEFSM_UPLOAD_DIR", uploads)
	t.Setenv("FREEFSM_SESSION_SECRET", "test-session")
	t.Setenv("FREEFSM_SETUP_TOKEN", "test-setup")
	t.Setenv("FREEFSM_LOG_FILE", "")
	t.Setenv("FREEFSM_DB_HOST", filepath.Join(root, "missing-socket"))
	t.Setenv("FREEFSM_DB_PASSWORD", "test-password")
	control, err := instancecontrol.New(state)
	if err != nil {
		t.Fatal(err)
	}
	release, err := control.ServiceLock()
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	for _, command := range []string{"-migrate", "-seed"} {
		t.Run(command, func(t *testing.T) {
			flag.CommandLine = flag.NewFlagSet("freefsm", flag.ContinueOnError)
			os.Args = []string{"freefsm", command}
			phase := new(processPhase)
			phase.set("startup")
			err := run(t.Context(), phase)
			if err == nil || !strings.Contains(err.Error(), "another service already owns this instance") || phase.value.Load() != "startup" {
				t.Fatalf("expected service lock refusal, phase=%v error=%v", phase.value.Load(), err)
			}
			// Manager construction creates backup/ before the first DB check.
			for _, path := range []string{filepath.Join(state, "backup"), filepath.Join(state, "maintenance"), uploads} {
				if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("expected %s to remain absent: %v", path, err)
				}
			}
		})
	}
}

func TestStartupRecoveryBeforeTCPBind(t *testing.T) {
	// An invalid address makes any premature listen attempt observable without
	// opening a socket. Even a late verification failure must take precedence.
	fail := errors.New("verification failed")
	for _, tc := range []struct {
		name   string
		result error
		cancel bool
		want   error
	}{
		{"failed", fail, false, fail},
		{"canceled", nil, true, context.Canceled},
		{"verified", nil, false, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			calls := 0
			listener, err := listenAfterRecovery(ctx, "missing-port", func(context.Context) error {
				calls++
				if tc.cancel {
					cancel()
				}
				return tc.result
			})
			if listener != nil {
				listener.Close()
				t.Fatal("unexpected listener")
			}
			if calls != 1 || err == nil {
				t.Fatalf("finish calls=%d, error=%v", calls, err)
			}
			if tc.want != nil {
				if !errors.Is(err, tc.want) {
					t.Fatalf("want %v, got %v", tc.want, err)
				}
			} else if !strings.Contains(err.Error(), "cannot bind FREEFSM_ADDR") {
				t.Fatalf("expected bind failure, got %v", err)
			}
		})
	}
}

func TestStartupRecoveryUnsupportedBuild(t *testing.T) {
	kind, flags, args, logger := config.BuildKind, flag.CommandLine, os.Args, slog.Default()
	stdin := os.Stdin
	empty, err := os.CreateTemp(t.TempDir(), "stdin")
	if err != nil {
		t.Fatal(err)
	}
	os.Stdin = empty
	t.Cleanup(func() {
		os.Stdin = stdin
		empty.Close()
		config.BuildKind, flag.CommandLine, os.Args = kind, flags, args
		slog.SetDefault(logger)
	})
	if !signal.Ignored(syscall.SIGPIPE) {
		t.Cleanup(func() { signal.Reset(syscall.SIGPIPE) })
	}
	config.BuildKind = "unsupported"
	t.Setenv("FREEFSM_SESSION_SECRET", "test-session")
	t.Setenv("FREEFSM_SETUP_TOKEN", "test-setup")
	t.Setenv("FREEFSM_DB_PASSWORD", "test-password")
	t.Setenv("FREEFSM_LOG_FILE", "")
	t.Setenv("FREEFSM_ADDR", "missing-port")
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"service", nil},
		{"migrate", []string{"-migrate"}},
		{"seed", []string{"-seed"}},
		{"admin", []string{"-recover-admin", "admin@example.invalid"}},
		{"review", []string{"-upgrade-review", "review"}},
		{"credentials", []string{"-credentials", "inventory"}},
		{"workflow", []string{"-workflow-preflight", "inventory.json"}},
		{"empty-admin", []string{"-recover-admin="}},
		{"empty-workflow", []string{"-workflow-preflight="}},
		{"positional", []string{"recover-admin"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			t.Chdir(root)
			state, uploads := filepath.Join(root, "state"), filepath.Join(root, "uploads")
			t.Setenv("FREEFSM_STATE_DIR", state)
			t.Setenv("FREEFSM_UPLOAD_DIR", uploads)
			t.Setenv("FREEFSM_DB_HOST", filepath.Join(root, "missing-socket"))
			control, err := instancecontrol.New(state)
			if err != nil {
				t.Fatal(err)
			}
			journal := filepath.Join(state, "backup", "journal.json")
			if err := os.MkdirAll(filepath.Dir(journal), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(journal, []byte("{"), 0600); err != nil {
				t.Fatal(err)
			}
			flag.CommandLine = flag.NewFlagSet("freefsm", flag.ContinueOnError)
			os.Args = append([]string{"freefsm"}, tc.args...)
			phase := new(processPhase)
			phase.set("startup")
			err = run(t.Context(), phase)
			switch tc.name {
			case "empty-admin", "empty-workflow", "positional":
				if err == nil || !strings.Contains(err.Error(), "arguments") || phase.logger.Load() != nil {
					t.Fatalf("invalid invocation reached configuration: %v", err)
				}
			case "credentials", "workflow":
				if !errors.Is(err, backup.ErrRecoveryRequired) || admissionClosed(state) {
					t.Fatalf("standalone maintenance must refuse the journal without recovery: %v", err)
				}
			default:
				var syntax *json.SyntaxError
				if !errors.As(err, &syntax) || !admissionClosed(state) || phase.value.Load() != "recovery" {
					t.Fatalf("expected closed recovery failure, phase=%v error=%v", phase.value.Load(), err)
				}
			}
			if data, err := os.ReadFile(journal); err != nil || string(data) != "{" {
				t.Fatalf("journal changed: %v", err)
			}
			if _, err := os.Lstat(uploads); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("unexpected upload initialization: %v", err)
			}
			unlock, err := control.OperationLock()
			if err != nil {
				t.Fatal(err)
			}
			unlock()
		})
	}
}
