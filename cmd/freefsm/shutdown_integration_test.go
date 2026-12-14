package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/freefsm-project/freefsm/internal/instancecontrol"
)

func awaitShutdownFixture(t *testing.T, description string, ready func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !ready(); {
		if time.Now().After(deadline) {
			t.Fatalf("did not reach %s", description)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestShutdownRealBackupUpload(t *testing.T) {
	binary, env, _ := installationFixture(t)
	root := t.TempDir()
	state, logPath := filepath.Join(root, "state"), filepath.Join(root, "application.log")
	env = append(env, "FREEFSM_STATE_DIR="+state, "FREEFSM_LOG_FILE="+logPath, "FREEFSM_LOG_LEVEL=warn")
	action := strings.Repeat("b", 64)
	staging := filepath.Join(state, "backup", action)
	var started time.Time
	outer := t
	if !t.Run("hold authenticated upload through SIGTERM", func(t *testing.T) {
		base, client := startInstallationHTTP(t, binary, env) // cleanup sends TERM and checks the exit status
		res := postInstallationForm(t, client, base, "/setup", url.Values{"token": {"disposable-setup"}, "name": {"Admin"}, "email": {"admin@example.test"}, "password": {"Bootstrap-109!"}, "confirm_password": {"Bootstrap-109!"}})
		res.Body.Close()
		if res.StatusCode != http.StatusSeeOther {
			t.Fatalf("account setup returned %d", res.StatusCode)
		}
		res = postInstallationForm(t, client, base, "/setup/company", url.Values{"business_name": {"Installation 109"}, "timezone": {"UTC"}})
		res.Body.Close()
		if res.StatusCode != http.StatusSeeOther {
			t.Fatalf("company setup returned %d", res.StatusCode)
		}
		page, err := client.Get(base + "/settings/backup")
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(page.Body)
		page.Body.Close()
		token := regexp.MustCompile(`data-csrf="([^"]+)"`).FindSubmatch(body)
		if err != nil || page.StatusCode != 200 || len(token) != 2 {
			t.Fatalf("cannot obtain backup page token: status=%d err=%v", page.StatusCode, err)
		}
		r, err := http.NewRequest("POST", base+"/settings/backup/upload", nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, cookie := range client.Jar.Cookies(r.URL) {
			r.AddCookie(cookie)
		}
		r.Header.Set("X-CSRF-Token", html.UnescapeString(string(token[1])))
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		r.Header.Set("Origin", base)
		r.Header.Set("Content-Type", "application/octet-stream")
		r.Header.Set("Content-Length", "4096")
		r.Header.Set("X-Archive-Password", `"disposable"`)
		r.Header.Set("X-Backup-Action", action)
		conn, err := net.DialTimeout("tcp", r.URL.Host, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		outer.Cleanup(func() { conn.Close() }) // client must stay connected until after process exit
		fmt.Fprintf(conn, "POST /settings/backup/upload HTTP/1.1\r\nHost: %s\r\n", r.URL.Host)
		if err := r.Header.Write(conn); err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(conn, "\r\nx"); err != nil {
			t.Fatal(err)
		}
		// This can only be true after authentication, claim and the first
		// actual network body read through the six-hour-deadline route.
		awaitShutdownFixture(t, "partially staged archive", func() bool {
			info, err := os.Stat(filepath.Join(staging, "archive.age"))
			return err == nil && info.Size() == 1
		})
		started = time.Now()
	}) {
		return
	}
	elapsed := time.Since(started)
	logs, err := os.ReadFile(logPath)
	if err != nil || !bytes.Contains(logs, []byte("outcome=clean")) || elapsed >= shutdownBound {
		t.Fatalf("upload stop: elapsed=%s no clean diagnostic or exceeded bound", elapsed)
	}
	if _, err := os.Stat(staging); !os.IsNotExist(err) {
		t.Fatalf("partial upload retained: %v", err)
	}
	t.Logf("authenticated HTTP/1 upload stalled after 1/4096 bytes; clean process exit in %s, staging released", elapsed)
}

// Use the application binary rather than an injected exit function. A full,
// open stdout pipe holds startup inside its first log write without any private
// runtime switch. The separate application log gives a synchronization point
// for sending the second signal only after the first has been observed.
func TestShutdownProcessLogSinks(t *testing.T) {
	binary, env, _ := installationFixture(t)
	t.Run("one-shot command keeps pipeline semantics", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, binary, "-migrate")
		cmd.Env = env
		cmd.Dir = t.TempDir()
		cmd.Stdout = shutdownLogPipe(t, false)
		if err := cmd.Run(); err == nil || ctx.Err() != nil || cmd.ProcessState == nil {
			t.Fatalf("expected broken output pipe, got %v", err)
		}
		status := cmd.ProcessState.Sys().(syscall.WaitStatus)
		if !status.Signaled() || status.Signal() != syscall.SIGPIPE {
			t.Fatalf("one-shot process did not retain SIGPIPE: %s", cmd.ProcessState)
		}
	})
	for _, tc := range []struct {
		name       string
		second     syscall.Signal
		fullStderr bool
		code       int
	}{
		{name: "clean_closed_pipes"},
		{name: "forced_closed_stderr", second: syscall.SIGINT, code: 130},
		{name: "forced_full_stderr", second: syscall.SIGTERM, fullStderr: true, code: 143},
		{name: "exhausted_full_stderr", fullStderr: true, code: 124},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			logPath := filepath.Join(root, "application.log")
			control, err := instancecontrol.New(filepath.Join(root, "state"))
			if err != nil {
				t.Fatal(err)
			}
			_, release, err := control.Enter(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			defer release()
			ctx, cancel := context.WithTimeout(t.Context(), shutdownBound+15*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, binary)
			cmd.Dir = root
			cmd.Env = append(env, "FREEFSM_STATE_DIR="+control.StateDir(), "FREEFSM_LOG_FILE="+logPath)
			if tc.code == 0 {
				cmd.Env = append(cmd.Env, "FREEFSM_LOG_LEVEL=error")
			}
			cmd.Stdout = shutdownLogPipe(t, tc.code != 0)
			cmd.Stderr = shutdownLogPipe(t, tc.fullStderr)
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			waited := false
			defer func() {
				if !waited {
					cmd.Process.Kill()
					cmd.Wait()
				}
			}()
			logged := func(text string) bool {
				b, err := os.ReadFile(logPath)
				return err == nil && bytes.Contains(b, []byte(text))
			}
			if tc.code == 0 {
				awaitShutdownFixture(t, "startup recovery", func() bool {
					_, err := os.Stat(filepath.Join(control.StateDir(), "maintenance"))
					return err == nil
				})
			} else {
				awaitShutdownFixture(t, "startup log write", func() bool { return logged("starting freefsm") })
			}
			start := time.Now()
			if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
				t.Fatal(err)
			}
			if tc.second != 0 {
				awaitShutdownFixture(t, "shutdown log write", func() bool { return logged("shutting down") })
				if err := cmd.Process.Signal(tc.second); err != nil {
					t.Fatal(err)
				}
			}
			err = cmd.Wait()
			waited = true
			elapsed := time.Since(start)
			if cmd.ProcessState.ExitCode() != tc.code || elapsed >= shutdownBound || ctx.Err() != nil {
				t.Fatalf("exit=%d want=%d elapsed=%s err=%v", cmd.ProcessState.ExitCode(), tc.code, elapsed, err)
			}
			if tc.code == 0 && !logged("outcome=clean") {
				t.Fatal("clean outcome absent from error-level application log")
			}
			if tc.code != 0 && !logged(fmt.Sprintf("exit_code=%d", tc.code)) {
				t.Fatal("terminal outcome absent from application log")
			}
			t.Logf("application exit=%d in %s", tc.code, elapsed)
		})
	}
}

func shutdownLogPipe(t *testing.T, full bool) *os.File {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close() })
	if !full {
		r.Close()
		return w
	}
	t.Cleanup(func() { r.Close() })
	fd := int(w.Fd())
	if err := syscall.SetNonblock(fd, true); err != nil {
		t.Fatal(err)
	}
	var data [4096]byte
	for _, block := range [][]byte{data[:], data[:1]} {
		for {
			_, err := syscall.Write(fd, block)
			if errors.Is(err, syscall.EAGAIN) {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := syscall.SetNonblock(fd, false); err != nil {
		t.Fatal(err)
	}
	return w
}
