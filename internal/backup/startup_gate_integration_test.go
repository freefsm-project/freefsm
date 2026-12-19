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

// Exercise the production entry point both up to bind and through a real
// worker claim on a recovered installation with migration 127 pending.
func TestUnsupportedExecutableRecoversInterruptedRestoreBeforeMigration(t *testing.T) {
	f := newCrashFixture(t)
	binary := filepath.Join(t.TempDir(), "freefsm")
	build := exec.Command("go", "build", "-ldflags=-X github.com/freefsm-project/freefsm/internal/config.BuildKind=unsupported", "-o", binary, "../../cmd/freefsm")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build unsupported identity: %v: %s", err, out)
	}
	t.Run("occupied-port", func(t *testing.T) {
		testInterruptedStartup(t, f, binary, false)
	})
	t.Run("pending-migration-and-worker", func(t *testing.T) {
		testInterruptedStartup(t, f, binary, true)
	})
}

func testInterruptedStartup(t *testing.T, f *crashFixture, binary string, legacy bool) {
	src, dst := f.manager(t, "source", legacy), f.manager(t, "destination", legacy)
	if legacy {
		prepareStartupClaim(t, src, dst)
	}
	dsn, err := url.Parse(dst.cfg.DSN)
	if err != nil {
		t.Fatal(err)
	}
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
	if stopped.Phase != "recovery-required" {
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

	address := "127.0.0.1:0"
	if !legacy {
		addr, err := net.Listen("tcp", address)
		if err != nil {
			t.Fatal(err)
		}
		defer addr.Close()
		address = addr.Addr().String()
	}
	run := func(expectClaim bool) string {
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
			"FREEFSM_ADDR="+address)
		if expectClaim {
			return runUntilStartupClaim(t, ctx, cmd, dst)
		}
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
	out := run(false)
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
	out = run(legacy)
	want := "cannot bind FREEFSM_ADDR"
	if legacy {
		want = "listening"
	}
	if !strings.Contains(out, "database migrations applied") || !strings.Contains(out, want) {
		t.Fatalf("verified recovery did not permit normal startup: %s", out)
	}
	assertCrashState(t, dst, "destination")
	if _, err := os.Stat(dst.journalPath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("verified recovery left journal: %v", err)
	}
}

// Install the same observer on both disposable databases so the archive and
// destination schemas match. Only the destination has work. A request without
// an account takes the normal claim path but cannot issue a token or send mail.
func prepareStartupClaim(t *testing.T, src, dst *Manager) {
	t.Helper()
	ctx := t.Context()
	for _, m := range []*Manager{src, dst} {
		c, err := m.connect(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close(ctx)
		var pending bool
		if err := c.QueryRow(ctx, `SELECT to_regclass('public.restore_email_policy') IS NULL
			AND NOT EXISTS (SELECT FROM schema_migrations WHERE name='127_restore_email_policy')`).Scan(&pending); err != nil || !pending {
			t.Fatalf("expected migration 127 pending: %v", err)
		}
		// Observe the claim transaction's own snapshot. Sampling the ledger
		// after shutdown could miss a worker admitted before migration.
		if _, err := c.Exec(ctx, `
			CREATE FUNCTION public.observe_startup_claim() RETURNS trigger LANGUAGE plpgsql AS $$
			BEGIN
				IF NOT EXISTS (SELECT FROM public.schema_migrations WHERE name='127_restore_email_policy') THEN
					PERFORM pg_notify('startup_claim', 'before migration');
				ELSIF NOT EXISTS (SELECT FROM public.restore_email_policy_import WHERE complete) THEN
					PERFORM pg_notify('startup_claim', 'before policy import');
				ELSE
					PERFORM pg_notify('startup_claim', (SELECT value FROM public.engine_crash_probe));
				END IF;
				RETURN NEW;
			END; $$;
			CREATE TRIGGER startup_claim AFTER UPDATE OF claimed_until ON public.password_recovery_requests
				FOR EACH ROW WHEN (OLD.claimed_until IS NULL AND NEW.claimed_until IS NOT NULL)
				EXECUTE FUNCTION public.observe_startup_claim()`); err != nil {
			t.Fatal(err)
		}
		if m == dst {
			if _, err := c.Exec(ctx, `
				UPDATE company_settings SET smtp_host='127.0.0.1', smtp_port=2525, smtp_from='sender@example.test';
				INSERT INTO password_recovery_requests(email,base_url) VALUES ('unknown@example.test','https://example.test/reset')`); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func runUntilStartupClaim(t *testing.T, ctx context.Context, cmd *exec.Cmd, dst *Manager) string {
	t.Helper()
	// LISTEN survives replacement of the public schema. Subscribe before
	// starting the process so even the first committed claim is observed.
	c, err := dst.connect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(ctx)
	if _, err := c.Exec(ctx, "LISTEN startup_claim"); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	wait, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- cmd.Wait()
		cancel()
	}()
	claim, err := c.WaitForNotification(wait)
	if err == nil {
		err = cmd.Process.Signal(os.Interrupt)
	}
	if err != nil {
		_ = cmd.Process.Kill()
	}
	if exit := <-done; err != nil || exit != nil {
		t.Fatalf("waiting for worker claim: %v, exit: %v: %s", err, exit, out.String())
	}
	if claim.Payload != "destination" {
		t.Fatalf("worker claimed outside migrated destination: %q", claim.Payload)
	}
	return out.String()
}
