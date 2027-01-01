package backup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestProtectedGrantCheckPreservesCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := verifyProtectedGrants(ctx, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
	expired, stop := context.WithDeadline(context.Background(), time.Time{})
	defer stop()
	if err := verifyProtectedGrants(expired, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected deadline, got %v", err)
	}
}

func TestProtectedGrantCheckUsesPublicSchema(t *testing.T) {
	ctx := context.Background()
	m := newCrashFixture(t).manager(t, "destination")
	c, err := m.connect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(ctx)
	exec := func(sql string) {
		t.Helper()
		if _, err := c.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	exec(`CREATE SCHEMA alternate; CREATE TABLE alternate.schema_migrations(name text);
		SET search_path = alternate, public`)
	if err := verifyProtectedGrants(ctx, c); err != nil {
		t.Fatal(err)
	}
	exec(`DELETE FROM public.schema_migrations WHERE name='055_authorization_expansion'`)
	if err := verifyProtectedGrants(ctx, c); err == nil {
		t.Fatal("installed function with missing public checkpoint passed")
	}
	// A compatibility fixture has neither the checkpoint nor the 055
	// function. The ledger itself may also be absent.
	exec(`ALTER FUNCTION public.authorization_new_permission() RENAME TO historical_fixture`)
	if err := verifyProtectedGrants(ctx, c); err != nil {
		t.Fatal(err)
	}
	exec(`ALTER TABLE public.schema_migrations RENAME TO historical_ledger`)
	if err := verifyProtectedGrants(ctx, c); err != nil {
		t.Fatal(err)
	}
	var schema string
	if err := c.QueryRow(ctx, `SELECT current_schema()`).Scan(&schema); err != nil || schema != "alternate" {
		t.Fatal("verification changed the connection search path")
	}
}

// Model a historical archive with valid schema, constraints and payload
// digests but an incomplete set of protected grants.
func removeBackupGrant(t *testing.T, m *Manager) {
	t.Helper()
	ctx := context.Background()
	c, err := m.connect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(ctx)
	if _, err := c.Exec(ctx, `ALTER TABLE public.authorization_grants DISABLE TRIGGER authorization_grant_guard;
		DELETE FROM public.authorization_grants WHERE role_id=1 AND permission='backup.restore';
		ALTER TABLE public.authorization_grants ENABLE TRIGGER authorization_grant_guard`); err != nil {
		t.Fatal(err)
	}
}

func TestRestoreRejectsMissingProtectedGrantBeforeCommit(t *testing.T) {
	ctx := context.Background()
	f := newCrashFixture(t)
	src, dst := f.manager(t, "source"), f.manager(t, "destination")
	removeBackupGrant(t, src)
	// Capture directly to simulate an earlier producer without reopening
	// admission on the invalid source.
	dir := t.TempDir()
	man, err := src.capture(ctx, dir, "source")
	if err != nil {
		t.Fatal(err)
	}
	if err := seal(ctx, dir, crashArchivePassword, man); err != nil {
		t.Fatal(err)
	}
	staged := stageCrashArchive(t, dst, filepath.Join(dir, "archive.age"))
	// Terminal restore status retains the diagnostic ID and category. The
	// matching operator diagnostic also records the phase before rollback.
	var reported Failure
	dst.cfg.ReportFailure = func(d Diagnostic) { reported = d.Failure }
	op, err := dst.StartRestore(ctx, 1, staged.ID, "destination", "destination")
	if err != nil {
		t.Fatal(err)
	}
	op = awaitOperation(t, dst, 1, op.ID)
	if op.Phase != "failed" || op.Failure.Category != FailureDatabaseApply || op.Outcome != "rollback" || op.Release != "verified-open" {
		t.Fatalf("restore phase=%s category=%s outcome=%s release=%s", op.Phase, op.Failure.Category, op.Outcome, op.Release)
	}
	if reported.DiagnosticID == "" || reported.DiagnosticID != op.Failure.DiagnosticID || reported.Phase != "protecting-instance" || reported.Category != FailureDatabaseApply {
		t.Fatalf("expected matching protected grant diagnostic, got phase=%s category=%s", reported.Phase, reported.Category)
	}
	if _, err := os.Stat(dst.journalPath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("rollback did not resolve journal")
	}
	ctx, leave, err := dst.cfg.Control.Enter(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer leave()
	c, err := dst.connect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(ctx)
	var intact bool
	if err := c.QueryRow(ctx, `SELECT (SELECT value FROM public.engine_crash_probe)='destination'
		AND EXISTS(SELECT FROM public.authorization_grants WHERE role_id=1 AND permission='backup.restore' AND scope='S')`).Scan(&intact); err != nil || !intact {
		t.Fatal("destination database or original protected grants lost")
	}
	if b, err := os.ReadFile(filepath.Join(dst.cfg.UploadDir, "a.bin")); err != nil || string(b) != "destination:a.bin" {
		t.Fatal("destination uploads lost")
	}
}

func TestRecoveryRefusesMissingProtectedGrant(t *testing.T) {
	ctx := context.Background()
	m := newCrashFixture(t).manager(t, "destination")
	removeBackupGrant(t, m)
	if err := m.Recover(ctx); err == nil || strings.Contains(err.Error(), "backup.restore") {
		t.Fatal("recovery accepted missing grant or exposed permission details")
	}
	if _, leave, err := m.cfg.Control.Enter(ctx); err == nil {
		leave()
		t.Fatal("recovery reopened admission")
	}
	c, err := m.connect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(ctx)
	var repaired bool
	if err := c.QueryRow(ctx, `SELECT EXISTS(SELECT FROM public.authorization_grants WHERE role_id=1 AND permission='backup.restore')`).Scan(&repaired); err != nil || repaired {
		t.Fatal("could not verify that the missing grant remained absent")
	}
}
