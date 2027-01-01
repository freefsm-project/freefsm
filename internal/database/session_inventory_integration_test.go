package database

import (
	"context"
	"errors"
	"io/fs"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

func sessionInventoryFixture(t *testing.T) (*DB, fstest.MapFS) {
	t.Helper()
	db := workflowUpgradeFixture(t, "")
	if _, err := db.Pool.Exec(context.Background(), `
		CREATE TABLE sessions(id bigint PRIMARY KEY, token_hash text UNIQUE NOT NULL,
			user_id bigint NOT NULL,created_at timestamptz NOT NULL,expires_at timestamptz NOT NULL);
		INSERT INTO sessions VALUES(1,'legacy',17,'2025-01-01 00:00:00.123456+00','2025-01-08 00:00:00.123456+00');
		CREATE TABLE session_upgrade_inventory (
			session_id bigint PRIMARY KEY,user_id bigint,recorded_kind text,
			recorded_issue_time timestamptz,recorded_last_use_time timestamptz,
			recorded_expiry timestamptz,recorded_revocation timestamptz,disposition text NOT NULL);
		INSERT INTO session_upgrade_inventory
			SELECT id,user_id,NULL,created_at,NULL,expires_at,NULL,'review-required' FROM sessions;
		INSERT INTO schema_migrations(name) VALUES('050_prior')`); err != nil {
		t.Fatal(err)
	}
	up, err := fs.ReadFile(MigrationFS(), "052_mobile_sessions.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	return db, fstest.MapFS{"052_mobile_sessions.up.sql": &fstest.MapFile{Data: up}}
}

func TestSessionInventoryConflictBeforeEarlierMigration(t *testing.T) {
	ctx := context.Background()
	db, files := sessionInventoryFixture(t)
	files["051_earlier.up.sql"] = &fstest.MapFile{Data: []byte("CREATE TABLE earlier_step(id int)")}
	for _, change := range []string{
		"user_id=NULL", "user_id=18", "recorded_kind='web'",
		"recorded_issue_time=recorded_issue_time+interval '1 microsecond'",
		"recorded_last_use_time=recorded_issue_time", "recorded_expiry=NULL",
		"recorded_revocation=recorded_expiry", "disposition='retain-recorded-deadline'",
	} {
		if _, err := db.Pool.Exec(ctx, `UPDATE session_upgrade_inventory SET `+change); err != nil {
			t.Fatal(err)
		}
		if err := db.Migrate(ctx, files); !errors.Is(err, errSessionInventoryConflict) {
			t.Fatalf("%s: expected conflict, got %v", change, err)
		}
		var intact bool
		mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT to_regclass('earlier_step') IS NULL
			AND (SELECT array_agg(name) FROM schema_migrations)=ARRAY['050_prior']
			AND NOT EXISTS(SELECT FROM pg_attribute WHERE attrelid='sessions'::regclass AND attname='kind')`), &intact)
		if !intact {
			t.Fatalf("%s: changed earlier checkpoint or sessions", change)
		}
		if _, err := db.Pool.Exec(ctx, `UPDATE session_upgrade_inventory SET user_id=s.user_id,
			recorded_kind=NULL,recorded_issue_time=s.created_at,recorded_last_use_time=NULL,
			recorded_expiry=s.expires_at,recorded_revocation=NULL,disposition='review-required'
			FROM sessions s WHERE session_id=s.id`); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Migrate(ctx, files); err != nil {
		t.Fatalf("matching retry: %v", err)
	}
}

func TestSessionInventoryRespectsApplied052AndLaterHistory(t *testing.T) {
	ctx := context.Background()
	db, files := sessionInventoryFixture(t)
	if err := db.Migrate(ctx, files); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO sessions
		(id,token_hash,user_id,kind,created_at,last_used_at,expires_at)
		VALUES(2,'later',23,'mobile','2025-03-01 00:00+00','2025-03-02 00:00+00','2025-04-01 00:00+00')`); err != nil {
		t.Fatal(err)
	}
	const lifecycle = "072_session_lifecycle.up.sql"
	up, err := fs.ReadFile(MigrationFS(), lifecycle)
	if err != nil {
		t.Fatal(err)
	}
	files[lifecycle] = &fstest.MapFile{Data: up}
	if err := db.Migrate(ctx, files); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `UPDATE sessions SET last_used_at='2025-03-03 00:00+00',
		expires_at='2025-04-02 00:00+00',revoked_at='2025-03-04 00:00+00' WHERE id=2`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx, files); err != nil {
		t.Fatalf("retry with valid post-052 history: %v", err)
	}
	var intact bool
	mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT recorded_kind='mobile'
		AND recorded_last_use_time='2025-03-02 00:00+00' AND recorded_expiry='2025-04-01 00:00+00'
		AND recorded_revocation IS NULL AND disposition='retain-recorded-deadline'
		FROM session_upgrade_inventory WHERE session_id=2`), &intact)
	if !intact {
		t.Fatal("post-052 history was rewritten")
	}
}

func TestSessionInventoryWaitsForWriters(t *testing.T) {
	for _, table := range []string{"sessions", "session_upgrade_inventory"} {
		t.Run(table, func(t *testing.T) {
			db, files := sessionInventoryFixture(t)
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			cfg := db.Pool.Config()
			cfg.ConnConfig.RuntimeParams["default_transaction_isolation"] = "repeatable read"
			pool, err := pgxpool.NewWithConfig(ctx, cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer pool.Close()
			writer, err := db.Pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer writer.Rollback(context.Background())
			change := `INSERT INTO sessions VALUES(2,'late',23,'2025-02-01 00:00+00','2025-02-02 00:00+00')`
			if table == "session_upgrade_inventory" {
				change = `UPDATE session_upgrade_inventory SET recorded_kind='web'`
			}
			if _, err := writer.Exec(ctx, change); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- (&DB{Pool: pool}).Migrate(ctx, files) }()
			for {
				var waiting bool
				mustMigrationScan(t, writer.QueryRow(ctx, `SELECT EXISTS(SELECT FROM pg_locks
					WHERE relation=$1::text::regclass AND mode='AccessExclusiveLock'
					AND NOT granted AND pg_backend_pid()=ANY(pg_blocking_pids(pid)))`, table), &waiting)
				if waiting {
					break
				}
				select {
				case err := <-done:
					t.Fatalf("052 did not wait for writer: %v", err)
				case <-time.After(10 * time.Millisecond):
				}
			}
			if err := writer.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			err = <-done
			if table == "session_upgrade_inventory" {
				if !errors.Is(err, errSessionInventoryConflict) {
					t.Fatalf("late conflict: %v", err)
				}
				var intact bool
				mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT recorded_kind='web'
					AND NOT EXISTS(SELECT FROM schema_migrations WHERE name='052_mobile_sessions')
					AND NOT EXISTS(SELECT FROM pg_attribute WHERE attrelid='sessions'::regclass AND attname='kind')
					FROM session_upgrade_inventory WHERE session_id=1`), &intact)
				if !intact {
					t.Fatal("late conflicting evidence or 052 checkpoint changed")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var matched int
			mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT count(*) FROM sessions s
				JOIN session_upgrade_inventory i ON i.session_id=s.id
				WHERE i.user_id=s.user_id AND i.recorded_issue_time=s.created_at AND i.recorded_expiry=s.expires_at
				AND i.recorded_kind IS NULL AND i.recorded_last_use_time IS NULL
				AND i.recorded_revocation IS NULL AND i.disposition='review-required'`), &matched)
			if matched != 2 {
				t.Fatalf("matched %d of 2 sessions", matched)
			}
		})
	}
}

func TestSessionInventoryRejectsFilteredSource(t *testing.T) {
	ctx := context.Background()
	db, files := sessionInventoryFixture(t)
	var bypass bool
	mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT rolsuper OR rolbypassrls
		FROM pg_roles WHERE rolname=current_user`), &bypass)
	if bypass {
		t.Skip("requires a disposable database role subject to row security")
	}
	if _, err := db.Pool.Exec(ctx, `DROP TABLE session_upgrade_inventory;
		ALTER TABLE sessions ENABLE ROW LEVEL SECURITY;
		ALTER TABLE sessions FORCE ROW LEVEL SECURITY`); err != nil {
		t.Fatal(err)
	}
	var hidden bool
	mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT NOT EXISTS(SELECT FROM sessions)`), &hidden)
	if !hidden {
		t.Fatal("fixture did not hide the legacy session")
	}
	if err := db.Migrate(ctx, files); !errors.Is(err, errSessionInventoryVisibility) {
		t.Fatalf("preflight accepted filtered source: %v", err)
	}
	// Exercise the locked path independently of the earlier visibility check.
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	_, err = captureSessionInventory(ctx, tx)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
		t.Fatalf("expected PostgreSQL to reject a filtered source read, got %v", err)
	}
}
