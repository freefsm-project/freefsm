//go:build linux || freebsd

package backup

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"
)

func TestAbandonedPostDataCannotCommitRestore(t *testing.T) {
	f := newCrashFixture(t)
	src, dst := f.manager(t, "source"), f.manager(t, "destination")
	upload := stageCrashArchive(t, dst, createCrashArchive(t, src))
	native, err := exec.LookPath("pg_restore")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	// Abandon exactly the first mutating post-data invocation. The child is
	// stopped before executing SQL; rollback later uses the real native tool.
	const wrapper = `#!/bin/sh
case " $* " in
  *" --exit-on-error "*" --section=post-data "*)
    if mkdir "$FREEFSM_TEST_ONCE" 2>/dev/null; then
      sh -c 'kill -STOP "$$"; exec "$@"' deferred "$FREEFSM_TEST_NATIVE_RESTORE" "$@" &
      exit 0
    fi
    ;;
esac
exec "$FREEFSM_TEST_NATIVE_RESTORE" "$@"
`
	if err := os.WriteFile(filepath.Join(dir, "pg_restore"), []byte(wrapper), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FREEFSM_TEST_NATIVE_RESTORE", native)
	t.Setenv("FREEFSM_TEST_ONCE", filepath.Join(dir, "once"))
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	rollingBack, resume := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(resume) })
	defer release()
	dst.checkpoint = func(point string) error {
		if point == "rollback-start" {
			close(rollingBack)
			<-resume
		}
		return nil
	}
	op, err := dst.StartRestore(t.Context(), 1, upload.ID, "destination", "destination")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { dst.wg.Wait(); close(done) }()
	select {
	case <-rollingBack:
	case <-done:
		op, err := dst.Status(1, op.ID)
		t.Fatalf("abandoned post-data did not roll back: phase=%s err=%v", op.Phase, err)
	case <-time.After(90 * time.Second):
		t.Fatal("restore did not reach rollback")
	}
	recoveryEvidence(t, dst) // verified original copy, replacing journal, admission closed
	db, err := dst.connect(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close(t.Context())
	var label string
	var hasPK bool
	const probe = `SELECT value,EXISTS(SELECT FROM pg_constraint WHERE conrelid='engine_crash_probe'::regclass AND contype='p') FROM engine_crash_probe`
	if err := db.QueryRow(t.Context(), probe).Scan(&label, &hasPK); err != nil || label != "source" || hasPK {
		t.Fatalf("expected imported data without post-data primary key: %q pk=%v err=%v", label, hasPK, err)
	}
	release()
	op = awaitOperation(t, dst, 1, op.ID)
	if op.Phase != "failed" {
		t.Fatalf("abandoned restore reported %+v", op)
	}
	assertCrashState(t, dst, "destination")
	if err := db.QueryRow(t.Context(), probe).Scan(&label, &hasPK); err != nil || label != "destination" || !hasPK {
		t.Fatalf("rollback did not restore original post-data: %q pk=%v err=%v", label, hasPK, err)
	}
	if _, err := os.Stat(dst.journalPath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("journal after verified rollback: %v", err)
	}
}

func TestForkedRestoreToolCannotOverlapRestart(t *testing.T) {
	f := newCrashFixture(t)
	src, dst := f.manager(t, "source"), f.manager(t, "destination")
	archive := createCrashArchive(t, src)
	native, err := exec.LookPath("pg_restore")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	// Wrap only the destructive post-data invocation. The actual matching-major
	// client opens its normal connection and runs its normal SQL.
	const script = `#!/bin/sh
case " $* " in
  *" --exit-on-error "*" --section=post-data "*)
    if [ -n "$FREEFSM_TEST_RESTORE_READY" ]; then
      printf '"forked-pg-restore"\n' > "$FREEFSM_TEST_RESTORE_READY.tmp"
      mv "$FREEFSM_TEST_RESTORE_READY.tmp" "$FREEFSM_TEST_RESTORE_READY"
      while [ ! -f "$FREEFSM_TEST_TOOL_DIR/go" ]; do sleep 0.05; done
      "$FREEFSM_TEST_NATIVE_RESTORE" "$@" &
      child=$!
      printf '%s %s\n' "$$" "$child" > "$FREEFSM_TEST_TOOL_DIR/pids"
      wait "$child"
      exit $?
    fi
    ;;
esac
exec "$FREEFSM_TEST_NATIVE_RESTORE" "$@"
`
	if err := os.WriteFile(filepath.Join(dir, "pg_restore"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FREEFSM_TEST_NATIVE_RESTORE", native)
	t.Setenv("FREEFSM_TEST_TOOL_DIR", dir)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	ctx := t.Context()
	locker, err := dst.connect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer locker.Close(ctx)
	observer, err := dst.connect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer observer.Close(ctx)
	var wrapper, tool int
	runCrashChild(t, dst, archive, "restore", "forked-pg-restore", func() {
		wait, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		if _, err := locker.Exec(wait, `BEGIN; LOCK TABLE engine_crash_probe IN ACCESS EXCLUSIVE MODE`); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "go"), nil, 0600); err != nil {
			t.Fatal(err)
		}
		for {
			var blocked bool
			err := observer.QueryRow(wait, `SELECT EXISTS(SELECT FROM pg_stat_activity
				WHERE application_name=$1 AND $2=ANY(pg_blocking_pids(pid)))`,
				restoreApplicationName, int32(locker.PgConn().PID())).Scan(&blocked)
			if err != nil {
				t.Fatal(err)
			}
			if blocked {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		pids, err := os.ReadFile(filepath.Join(dir, "pids"))
		if err != nil {
			t.Fatal(err)
		}
		if n, err := fmt.Sscan(string(pids), &wrapper, &tool); n != 2 || err != nil || wrapper <= 1 || tool <= 1 || wrapper == tool {
			t.Fatalf("wrapper/native process evidence: %q %v", pids, err)
		}
	})
	if err := dst.waitForToolRelease(ctx); err != nil {
		t.Fatal(err)
	}
	for _, pid := range []int{wrapper, tool} {
		if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
			t.Fatalf("tool process %d not reaped at recovery gate: %v", pid, err)
		}
	}
	original := recoveryEvidence(t, dst)
	generationPath := filepath.Join(dst.root, "schema-generation.json")
	generation, err := os.ReadFile(generationPath)
	if err != nil {
		t.Fatal(err)
	}
	// Positive control for delayed server-side disconnect: retain a real
	// backend with the restore identity until the first recovery has refused.
	if _, err := observer.Exec(ctx, `SELECT set_config('application_name',$1,false)`, restoreApplicationName); err != nil {
		t.Fatal(err)
	}
	attempt, cancel := context.WithTimeout(ctx, 10*time.Second)
	err = dst.Recover(attempt)
	cancel()
	if err == nil || !bytes.Equal(original, recoveryEvidence(t, dst)) {
		t.Fatal("live restore backend did not preserve the recovery fence")
	}
	after, err := os.ReadFile(generationPath)
	if err != nil || !bytes.Equal(generation, after) {
		t.Fatalf("rollback began before database quiescence: %v", err)
	}
	if _, err := locker.Exec(ctx, "ROLLBACK"); err != nil {
		t.Fatal(err)
	}
	if err := observer.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if err := dst.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	assertCrashState(t, dst, "destination")
}
