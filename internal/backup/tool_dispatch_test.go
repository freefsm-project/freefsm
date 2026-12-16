//go:build linux || freebsd

package backup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestGuardianDispatch(t *testing.T) {
	const mode = "FREEFSM_TEST_GUARDIAN_DISPATCH"
	if os.Getenv(mode) == "echo" {
		_ = json.NewEncoder(os.Stdout).Encode(os.Args)
		os.Exit(0)
	}
	if os.Getenv(mode) == "clients" {
		m := storageManager(t)
		for _, tool := range []string{"pg_dump", "pg_restore"} {
			cmd := exec.CommandContext(t.Context(), tool, "--version")
			var out strings.Builder
			cmd.Stdout = &out
			if err := m.runTool(t.Context(), cmd); err != nil || !strings.Contains(out.String(), tool+" (PostgreSQL)") {
				t.Fatalf("%s: %q %v", tool, out.String(), err)
			}
		}
		return
	}

	installed := shortGuardianExecutable(t)
	t.Run("short_install_both_clients", func(t *testing.T) {
		for _, tool := range []string{"pg_dump", "pg_restore"} {
			if _, err := exec.LookPath(tool); err != nil {
				t.Skipf("%s missing on PATH", tool)
			}
		}
		cmd := exec.CommandContext(t.Context(), installed, "-test.run=^TestGuardianDispatch$")
		cmd.Env = append(os.Environ(), mode+"=clients")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	})

	// Simulate the exact incoming argv on FreeBSD after it uses the real
	// executable name. Check the actual child's entire argv, not just status.
	const selector = "--freefsm-internal-postgres-tool-guardian-v1"
	original := []string{"tool", "-test.run=^TestGuardianDispatch$", "--", "", "a b", selector}
	guard := append([]string{selector, installed}, original...)
	run := func(t *testing.T, args []string, files []*os.File, name string) ([]byte, int) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, installed, args...)
		cmd.Args[0] = name
		cmd.Env = append(os.Environ(), mode+"=echo")
		cmd.ExtraFiles = files
		out, err := cmd.CombinedOutput()
		var exit *exec.ExitError
		if ctx.Err() != nil || (err != nil && !errors.As(err, &exit)) {
			t.Fatalf("dispatch: %v (%v): %s", err, ctx.Err(), out)
		}
		return out, cmd.ProcessState.ExitCode()
	}
	lease, err := storageManager(t).toolLease()
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	for _, tc := range []struct {
		name  string
		flags int
	}{{"blocking", 0}, {"nonblocking", unix.O_NONBLOCK}} {
		t.Run("rejected_pipe_flags/"+tc.name, func(t *testing.T) {
			// os.Pipe's Fd method can itself switch to blocking mode. Use an
			// explicitly configured pipe so we test the guardian's effect.
			var fds [2]int
			if err := unix.Pipe2(fds[:], unix.O_CLOEXEC|tc.flags); err != nil {
				t.Fatal(err)
			}
			reader := os.NewFile(uintptr(fds[0]), "inherited reader")
			writer := os.NewFile(uintptr(fds[1]), "unrelated writer")
			defer reader.Close()
			defer writer.Close()
			fd := reader.Fd()
			before, err := unix.FcntlInt(fd, unix.F_GETFL, 0)
			if err != nil || before&unix.O_NONBLOCK != tc.flags {
				t.Fatalf("initial flags=%#x err=%v", before, err)
			}
			for _, greeting := range []string{"", "bad", guardianHello + "!"} {
				if _, err := writer.WriteString(greeting); err != nil {
					t.Fatal(err)
				}
				if out, code := run(t, guard, []*os.File{reader, lease}, installed); code != 125 || len(out) != 0 {
					t.Fatalf("malformed handshake: %d %q", code, out)
				}
				after, err := unix.FcntlInt(fd, unix.F_GETFL, 0)
				if err != nil || after != before {
					t.Fatalf("parent's flags changed after rejecting %q: %#x -> %#x, err=%v", greeting, before, after, err)
				}
			}
		})
	}
	for _, invalid := range []struct {
		name  string
		args  []string
		files []*os.File
	}{
		{"missing_arguments", []string{selector}, nil},
		{"empty_target", []string{selector, "", "tool"}, []*os.File{r, lease}},
		{"missing_fds", guard, nil},
		{"swapped_fds", guard, []*os.File{lease, r}},
		{"missing_handshake", guard, []*os.File{r, lease}},
	} {
		t.Run(invalid.name, func(t *testing.T) {
			if out, code := run(t, invalid.args, invalid.files, installed); code != 125 || len(out) != 0 {
				t.Fatalf("malformed guardian invocation: %d %q", code, out)
			}
		})
	}
	t.Run("argv_preserved", func(t *testing.T) {
		if _, err := w.WriteString("freefsm-guardian:1\n"); err != nil {
			t.Fatal(err)
		}
		out, code := run(t, guard, []*os.File{r, lease}, installed)
		want, _ := json.Marshal(original)
		if code != 0 || !bytes.Equal(bytes.TrimSpace(out), want) {
			t.Fatalf("exit %d, argv %s, want %s", code, out, want)
		}
	})
	t.Run("ordinary_argv", func(t *testing.T) {
		args := []string{"-test.run=^TestGuardianDispatch$", "--", selector}
		out, code := run(t, args, nil, "freefsm-internal-postgres-tool-guardian")
		if code != 0 || !bytes.Contains(out, []byte(selector)) {
			t.Fatalf("ordinary entry dispatched as guardian: %d %s", code, out)
		}
	})
}
