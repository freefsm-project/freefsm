package backup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Use the production entry point on the same interrupted destination. An
// occupied address terminates the successful run at bind, before any worker
// can mutate the recovered evidence. No production failpoint is needed.
func TestUnsupportedExecutableRecoversInterruptedRestoreBeforeMigration(t *testing.T) {
	f := newCrashFixture(t)
	src, dst := f.manager(t, "source"), f.manager(t, "destination")
	dsn, err := url.Parse(dst.cfg.DSN)
	if err != nil {
		t.Fatal(err)
	}
	// Production config encodes even an empty password. The restore journal
	// binds the exact DSN string, not merely its effective PostgreSQL target.
	dsn.User = url.UserPassword(dsn.User.Username(), "")
	dst.cfg.DSN = dsn.String()
	archive := createCrashArchive(t, src)
	op := stageCrashArchive(t, dst, archive)
	disconnected := make(chan struct{})
	dst.checkpoint = func(point string) error {
		if point == "replacing-durable" {
			<-disconnected
		}
		if point == "database-dropped" {
			dst.BeginShutdown()
		}
		return nil
	}
	request, disconnect := context.WithCancel(t.Context())
	_, err = dst.StartRestore(request, 1, op.ID, "destination", "destination")
	disconnect()
	close(disconnected)
	if err != nil {
		t.Fatal(err)
	}
	stopped := awaitOperation(t, dst, 1, op.ID)
	if stopped.Phase != "failed" {
		t.Fatalf("interrupted restore reported %+v", stopped)
	}
	dst.Shutdown()
	original := recoveryEvidence(t, dst)
	var state journal
	if err := json.Unmarshal(original, &state); err != nil {
		t.Fatal(err)
	}
	checkDropped := func() {
		t.Helper()
		conn, err := dst.connect(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close(t.Context())
		var absent bool
		if err := conn.QueryRow(t.Context(), `SELECT to_regnamespace('public') IS NULL`).Scan(&absent); err != nil || !absent {
			t.Fatalf("expected dropped schema, got absent=%t err=%v", absent, err)
		}
	}
	checkDropped()

	binary := filepath.Join(t.TempDir(), "freefsm")
	build := exec.Command("go", "build", "-ldflags=-X github.com/freefsm-project/freefsm/internal/config.BuildKind=unsupported", "-o", binary, "../../cmd/freefsm")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build unsupported identity: %v: %s", err, out)
	}
	addr, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer addr.Close()
	run := func() string {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, binary)
		for _, setting := range os.Environ() {
			if !strings.HasPrefix(setting, "FREEFSM_") && !strings.HasPrefix(setting, "PG") {
				cmd.Env = append(cmd.Env, setting)
			}
		}
		cmd.Env = append(cmd.Env, "FREEFSM_DB_HOST="+dsn.Hostname(), "FREEFSM_DB_PORT="+dsn.Port(),
			"FREEFSM_DB_USER="+dsn.User.Username(), "FREEFSM_DB_NAME="+strings.TrimPrefix(dsn.Path, "/"),
			"FREEFSM_SESSION_SECRET=disposable-session", "FREEFSM_SETUP_TOKEN=disposable-setup",
			"FREEFSM_STATE_DIR="+dst.cfg.StateDir, "FREEFSM_UPLOAD_DIR="+dst.cfg.UploadDir,
			"FREEFSM_ADDR="+addr.Addr().String())
		out, err := cmd.CombinedOutput()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 1 || ctx.Err() != nil {
			t.Fatalf("unexpected startup outcome %v: %s", err, out)
		}
		return string(out)
	}
	// Temporarily withhold a required verified file. The candidate must leave
	// the dropped database alone and retain all evidence for another restart.
	payload := filepath.Join(dst.root, state.Recovery, "database.dump")
	saved := filepath.Join(dst.cfg.StateDir, "withheld.dump")
	if err := os.Rename(payload, saved); err != nil {
		t.Fatal(err)
	}
	out := run()
	if !strings.Contains(out, "recovery material failed verification") || strings.Contains(out, "database connected") || strings.Contains(out, "listening") {
		t.Fatalf("recovery denial did not precede ordinary startup: %s", out)
	}
	checkDropped()
	assertCrashMaintenance(t, dst)
	b, err := os.ReadFile(dst.journalPath())
	if err != nil || !bytes.Equal(original, b) {
		t.Fatalf("denial changed journal: %v", err)
	}
	if err := os.Rename(saved, payload); err != nil {
		t.Fatal(err)
	}
	out = run()
	if !strings.Contains(out, "database migrations applied") || !strings.Contains(out, "cannot bind FREEFSM_ADDR") {
		t.Fatalf("verified recovery did not permit normal startup: %s", out)
	}
	assertCrashState(t, dst, "destination")
	if _, err := os.Stat(dst.journalPath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("verified recovery left journal: %v", err)
	}
}
