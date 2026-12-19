package backup

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestShutdownWhileRestoreDrainsRetainsActivity(t *testing.T) {
	m := storageManager(t)
	defer m.Shutdown()
	m.cfg.ResetConnections = func() {}
	m.cfg.ActivitySink = func(context.Context, ActivityEvent) error {
		t.Error("activity published before drain")
		return nil
	}
	j, unlock, err := m.newJob(7, "upload")
	if err != nil {
		t.Fatal(err)
	}
	j.active, j.Phase = false, "ready"
	unlock()
	m.wg.Done()
	// Model a previously admitted request holding the shared lock. No
	// database or policy access is possible until this reader leaves.
	reader, err := os.OpenFile(filepath.Join(m.cfg.StateDir, "admission.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	if err := syscall.Flock(int(reader.Fd()), syscall.LOCK_SH); err != nil {
		t.Fatal(err)
	}
	actor := ActivityActor{ID: 7, Name: "Administrator"}
	if _, err := m.StartRestoreFor(t.Context(), actor, j.ID, "destination", "destination"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(m.cfg.StateDir, "maintenance")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("restore never reached admission drain")
		}
		time.Sleep(time.Millisecond)
	}
	m.Shutdown()
	var durable journal
	data, err := os.ReadFile(m.journalPath())
	if err != nil || json.Unmarshal(data, &durable) != nil || durable.Phase != "capturing" ||
		durable.Start == nil || durable.Start.Action != "restore_started" || durable.Start.Actor.ID != actor.ID ||
		durable.Outcome == nil || durable.Outcome.Action != "restore_failed" ||
		durable.Outcome.FailureCategory != string(FailureRecoveryRequired) || durable.Start.Key == durable.Outcome.Key {
		t.Fatalf("lost interrupted restore evidence: %+v, %v", durable, err)
	}
}

func TestShutdownReleasesBlockedUpload(t *testing.T) {
	m := storageManager(t)
	r, w := io.Pipe()
	defer w.Close()
	result := make(chan error, 1)
	go func() {
		_, err := m.StageUpload(t.Context(), 1, r, "password")
		result <- err
	}()
	// Writing one byte proves the job has been admitted and the copy started;
	// leave the writer open to model a stalled HTTP upload.
	if _, err := w.Write([]byte("x")); err != nil {
		t.Fatal(err)
	}
	m.BeginShutdown()
	select {
	case err := <-result:
		if err == nil {
			t.Fatal("interrupted upload acknowledged")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("upload stayed blocked on input")
	}
	m.Shutdown()
	if _, err := m.StartBackupAction(ActivityActor{ID: 1}, strings.Repeat("a", 64), "source", "password"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("new admission: %v", err)
	}
	unlock, err := m.cfg.Control.OperationLock()
	if err != nil {
		t.Fatal(err)
	}
	unlock()
}

func TestShutdownInterruptsContendedInitiation(t *testing.T) {
	m := storageManager(t)
	if err := privateDir(m.initiationRoot()); err != nil {
		t.Fatal(err)
	}
	lock, err := os.Create(filepath.Join(m.initiationRoot(), "admission.lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat("b", 64)
	result := make(chan error, 1)
	go func() {
		_, err := m.StartBackupAction(ActivityActor{ID: 1}, id, "source", "password")
		result <- err
	}()
	select {
	case err := <-result:
		t.Fatalf("admission did not wait for concurrent issuer: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	m.BeginShutdown()
	select {
	case err := <-result:
		if !errors.Is(err, ErrInvalid) {
			t.Fatalf("admission outcome: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("receipt lock blocked shutdown")
	}
	r, err := m.InitiationStatus(id)
	if err != nil || r.Disposition != "not_received" {
		t.Fatalf("unadmitted receipt: %+v %v", r, err)
	}
	m.Shutdown()
}

// Keep the actual image path shorter than /usr/local/bin/freefsm regardless
// of TMPDIR. A symlink would resolve to the original, long test binary path.
func shortGuardianExecutable(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	path := filepath.Join(dir, "f")
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	in, err := os.Open(executable)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0700)
	if err != nil {
		t.Fatal(err)
	}
	_, err = io.Copy(out, in)
	if err := errors.Join(err, out.Close()); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestForcedServiceExitStopsPostgresTool(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "freebsd" {
		t.Skip("native service targets")
	}
	const helper = "FREEFSM_BACKUP_TOOL_PARENT"
	const wrapperMode = "FREEFSM_BACKUP_FORKING_WRAPPER"
	if os.Getenv(wrapperMode) == "1" {
		child := exec.Command("sleep", "60")
		child.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if err := child.Start(); err != nil {
			t.Fatal(err)
		}
		fmt.Println(os.Getpid(), child.Process.Pid)
		t.Fatal(child.Wait())
	}
	if dir := os.Getenv(helper); dir != "" {
		m := &Manager{cfg: Config{StateDir: dir}}
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestForcedServiceExitStopsPostgresTool$")
		cmd.Env = append(os.Environ(), wrapperMode+"=1")
		cmd.Stdout = os.Stdout
		t.Fatal(m.runTool(t.Context(), cmd)) // the parent should have been killed
	}
	// The wrapper reports both PIDs before we kill the service helper. Its
	// descendant is in another session and did not inherit the lease fd.
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	cmd := exec.Command(shortGuardianExecutable(t), "-test.run=^TestForcedServiceExitStopsPostgresTool$")
	m := storageManager(t)
	cmd.Env = append(os.Environ(), helper+"="+m.cfg.StateDir)
	cmd.Stdout = w
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	_ = w.Close()
	if err := r.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(r)
	line, err := reader.ReadString('\n')
	var wrapper, descendant int
	if err != nil {
		t.Fatal(err)
	}
	if n, err := fmt.Sscan(line, &wrapper, &descendant); err != nil || n != 2 || wrapper <= 1 || descendant <= 1 || wrapper == descendant {
		t.Fatalf("invalid wrapper and descendant: %q %v", line, err)
	}
	// A capture can leave a guardian but no journal. Restart still has to
	// wait for the tool before handing the caller migration ownership.
	wait, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if startup, err := m.BeginStartup(wait); !errors.Is(err, context.DeadlineExceeded) {
		if startup != nil {
			startup.Close()
		}
		t.Fatalf("startup with live tool: %v", err)
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err == nil {
		t.Fatal("expected forced parent termination")
	}
	startup, err := m.BeginStartup(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer startup.Close()
	for _, pid := range []int{wrapper, descendant} {
		if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
			t.Fatalf("tool PID %d still exists after release: %v", pid, err)
		}
	}
	if _, err := reader.ReadByte(); !errors.Is(err, io.EOF) {
		t.Fatalf("tool still held output: %v", err)
	}
}

func TestShutdownJoinsPostgresTool(t *testing.T) {
	m := storageManager(t)
	j, unlock, err := m.newJob(1, "backup")
	if err != nil {
		t.Fatal(err)
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	result := make(chan error, 1)
	m.run(j, unlock, func(ctx context.Context) error {
		// The shell and its sleeping child both hold the output descriptor.
		err := m.command(ctx, "sh", w, "-c", "sleep 60 & printf x; wait")
		result <- err
		return err
	})
	if err := r.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(r, make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
	m.BeginShutdown()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("tool outcome: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("tool did not stop")
	}
	m.Shutdown()
	if _, err := os.Stat(filepath.Join(j.dir, "lease.lock")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("job lease survived failed operation: %v", err)
	}
}

func TestExitedToolWrapperDoesNotLeaveOutputPipeOrDescendant(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "freebsd" {
		t.Skip("native service targets")
	}
	for _, tc := range []struct {
		name, script string
		want         int
	}{
		{"abandoned_success", `sleep 60 & echo $!; exit 0`, 125},
		{"abandoned_failure", `sleep 60 & echo $!; exit 7`, 7},
		{"joined_success", `true & child=$!; echo "$child"; wait "$child"`, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := storageManager(t)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, "sh", "-c", tc.script)
			var output strings.Builder
			cmd.Stdout = &output
			err := m.runTool(ctx, cmd)
			code := 0
			if err != nil {
				var exit *exec.ExitError
				if !errors.As(err, &exit) {
					t.Fatal(err)
				}
				code = exit.ExitCode()
			}
			if ctx.Err() != nil || code != tc.want {
				t.Fatalf("exit=%d want=%d (%v)", code, tc.want, ctx.Err())
			}
			pid, err := strconv.Atoi(strings.TrimSpace(output.String()))
			if err != nil || pid <= 1 {
				t.Fatalf("invalid descendant PID: %q", output.String())
			}
			if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
				t.Fatalf("descendant remained after wrapper exit: %v", err)
			}
		})
	}
}
