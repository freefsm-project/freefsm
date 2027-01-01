package backup

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/freefsm-project/freefsm/internal/database"
	"github.com/freefsm-project/freefsm/internal/instancecontrol"
	"github.com/freefsm-project/freefsm/internal/testutil"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestMigrationFileCheckGate(t *testing.T) {
	for _, tc := range []struct {
		name   string
		source database.MigrationSource
		want   bool
	}{
		{"pre-025", database.MigrationSource{Pending: true}, false},
		{"pre-028", database.MigrationSource{Pending: true, HasFiles: true}, true},
		{"pending", database.MigrationSource{Pending: true, HasFiles: true, HasInvoiceLogo: true}, true},
		{"current", database.MigrationSource{HasFiles: true, HasInvoiceLogo: true}, false},
	} {
		if got := tc.source.NeedsFileCheck(); got != tc.want {
			t.Errorf("%s: needs file check = %v", tc.name, got)
		}
	}
	closed := Startup{done: true}
	if err := closed.CheckMigrationFiles(t.Context(), true); !errors.Is(err, ErrRecoveryRequired) {
		t.Fatalf("closed startup allowed source check: %v", err)
	}
}

func TestMigrationFileCheckBeforeSettlement(t *testing.T) {
	ctx := t.Context()
	dsn := testutil.InstanceDatabase(t)
	root := t.TempDir()
	control, err := instancecontrol.New(filepath.Join(root, "state"))
	if err != nil {
		t.Fatal(err)
	}
	uploads := filepath.Join(root, "uploads")
	m, err := New(Config{DSN: dsn, UploadDir: uploads, StateDir: control.StateDir(), Control: control, BuildKind: BuildDevelopment})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Shutdown()
	startup, err := m.BeginStartup(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer startup.Close()
	if err := os.MkdirAll(uploads, 0700); err != nil {
		t.Fatal(err)
	}
	db, err := database.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	all := database.MigrationFS()
	names, err := fs.Glob(all, "*.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	installBefore := func(cutoff string) {
		t.Helper()
		prefix := fstest.MapFS{}
		for _, name := range names {
			if name >= cutoff {
				break
			}
			data, err := fs.ReadFile(all, name)
			if err != nil {
				t.Fatal(err)
			}
			prefix[name] = &fstest.MapFile{Data: data}
		}
		if err := db.Migrate(ctx, prefix); err != nil {
			t.Fatal(err)
		}
	}
	installBefore("025_")
	if source, err := db.InspectMigrationSource(ctx); err != nil || !source.Pending || source.NeedsFileCheck() {
		t.Fatalf("pre-025 source: %+v, %v", source, err)
	}
	installBefore("028_")
	path := filepath.Join(uploads, "legacy.bin")
	if _, err := db.Pool.Exec(ctx, `INSERT INTO users(id,email,name,password_hash) VALUES(11,'fixture@test','fixture','x');
		INSERT INTO customers(id,display_name) VALUES(12,'fixture')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO files(object_type,object_id,uploaded_by,original_name,stored_name,mime_type,file_size,file_path)
		VALUES('customer',12,11,'fixture','legacy.bin','text/plain',3,$1)`, path); err != nil {
		t.Fatal(err)
	}
	check := func(logos, wantFailure bool) {
		t.Helper()
		source, err := db.InspectMigrationSource(ctx)
		if err != nil || !source.NeedsFileCheck() || source.HasInvoiceLogo != logos {
			t.Fatalf("source: %+v, %v", source, err)
		}
		err = startup.CheckMigrationFiles(ctx, source.HasInvoiceLogo)
		if wantFailure {
			if err == nil || sanitizedCause(err).Category != FailureFileReferences {
				t.Fatalf("expected File reference rejection: %v", err)
			}
		} else if err != nil {
			t.Fatal(err)
		}
	}
	check(false, true) // missing bytes
	if err := os.WriteFile(path, []byte("ab"), 0600); err != nil {
		t.Fatal(err)
	}
	check(false, true) // recorded size, no digest column yet
	if err := os.WriteFile(path, []byte("abc"), 0600); err != nil {
		t.Fatal(err)
	}
	check(false, false)
	installBefore("042_")
	if _, err := db.Pool.Exec(ctx, `UPDATE company_settings SET invoice_logo_path=$1`, filepath.Join(uploads, "logo")); err != nil {
		t.Fatal(err)
	}
	check(true, true)
	if _, err := db.Pool.Exec(ctx, `UPDATE company_settings SET invoice_logo_path=$1`, path); err != nil {
		t.Fatal(err)
	}
	check(true, false)
	t.Run("filtered Files cannot appear empty", func(t *testing.T) {
		var bypass bool
		if err := db.Pool.QueryRow(ctx, `SELECT rolsuper OR rolbypassrls FROM pg_roles WHERE rolname=current_user`).Scan(&bypass); err != nil {
			t.Fatal(err)
		}
		if bypass {
			t.Skip("requires a role subject to forced row security")
		}
		if _, err := db.Pool.Exec(ctx, `ALTER TABLE files ENABLE ROW LEVEL SECURITY; ALTER TABLE files FORCE ROW LEVEL SECURITY`); err != nil {
			t.Fatal(err)
		}
		var pgErr *pgconn.PgError
		if err := startup.CheckMigrationFiles(ctx, true); !errors.As(err, &pgErr) || pgErr.Code != "42501" {
			t.Fatalf("expected PostgreSQL to reject filtered Files: %v", err)
		}
	})
}

func TestAdmissionStartupOwnsInitializationUntilVerifiedFinish(t *testing.T) {
	ctx := context.Background()
	dsn := testutil.InstanceDatabase(t)
	root := t.TempDir()
	c, err := instancecontrol.New(filepath.Join(root, "state"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := Config{DSN: dsn, UploadDir: filepath.Join(root, "uploads"), StateDir: c.StateDir(), Control: c, BuildKind: BuildDevelopment}
	m, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Shutdown()
	startup, err := m.BeginStartup(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer startup.Close()
	peer, err := instancecontrol.New(c.StateDir())
	if err != nil {
		t.Fatal(err)
	}
	assertClosed := func() {
		t.Helper()
		if _, release, err := peer.Enter(ctx); !errors.Is(err, instancecontrol.ErrMaintenance) {
			if release != nil {
				release()
			}
			t.Fatalf("initialization admitted: %v", err)
		}
		if unlock, err := peer.OperationLock(); !errors.Is(err, instancecontrol.ErrOperationBusy) {
			if unlock != nil {
				unlock()
			}
			t.Fatalf("initialization lost operation reservation: %v", err)
		}
	}
	assertClosed()
	db, err := database.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(ctx, database.MigrationFS()); err != nil {
		t.Fatal(err)
	}
	if source, err := db.InspectMigrationSource(ctx); err != nil || source.Pending || !source.HasFiles || !source.HasInvoiceLogo || source.NeedsFileCheck() {
		t.Fatalf("current source: %+v, %v", source, err)
	}
	if err := os.MkdirAll(cfg.UploadDir, 0700); err != nil {
		t.Fatal(err)
	}
	assertClosed()
	if err := startup.Finish(ctx); err != nil {
		t.Fatal(err)
	}
	if err := startup.Finish(ctx); !errors.Is(err, ErrRecoveryRequired) {
		t.Fatalf("reused startup lease: %v", err)
	}
	cfg.Control = peer
	restarted, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Shutdown()
	for range 2 {
		if err := restarted.Recover(ctx); err != nil {
			t.Fatal(err)
		}
		_, release, err := peer.Enter(ctx)
		if err != nil {
			t.Fatal(err)
		}
		release()
	}
}
