package database

import (
	"context"
	"os"
	"strings"
	"testing"
)

func TestTimeEntryPreflightAt018BeforeAnyCheckpoint(t *testing.T) {
	db := workflowUpgradeFixture(t, "019_")
	ctx := context.Background()
	if _, err := db.Pool.Exec(ctx, `
		INSERT INTO users(email,password_hash,name) VALUES ('one@test','x','One'),('two@test','x','Two');
		INSERT INTO time_entries(user_id,clock_in) SELECT id,'2020-01-01 08:00Z' FROM users`); err != nil {
		t.Fatal(err)
	}
	if err := db.CheckMigrationSource(ctx); err != nil {
		t.Fatalf("one open entry per user: %v", err)
	}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO time_entries(user_id,clock_in)
		SELECT id,'2020-01-01 08:00Z' FROM users WHERE email='one@test'`); err != nil {
		t.Fatal(err)
	}
	if err := db.CheckMigrationSource(ctx); err == nil || !strings.Contains(err.Error(), "multiple recorded active entries") {
		t.Fatalf("018 source inspection: %v", err)
	}
	if err := db.Migrate(ctx, settlementMigrationFS(t)); err == nil || !strings.Contains(err.Error(), "multiple recorded active entries") {
		t.Fatalf("018 upgrade: %v", err)
	}
	var advanced bool
	mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT FROM schema_migrations WHERE name >= '019_')`), &advanced)
	if advanced {
		t.Fatal("upgrade committed a checkpoint before rejecting ambiguous clocks")
	}
}

func TestTimeEntryPreflightBeforeSettlement(t *testing.T) {
	dsn := os.Getenv("FREEFSM_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set FREEFSM_TEST_DATABASE_URL to run PostgreSQL migration tests")
	}
	db, ctx := migrationDatabaseThrough041(t, dsn)
	seedLegacySettlement(t, ctx, db, `[{"id":"paper","amount":25,"method":"cash","date":"2020-01-02"}]`,
		`[{"title":"Work","quantity":1,"unit_price":100}]`, "Sent")
	if _, err := db.Pool.Exec(ctx, `
		INSERT INTO jobs(company_id,customer_id,job_type,deleted_at)
			SELECT company_id,id,'Archived Job',now() FROM customers;
		INSERT INTO time_entries(user_id,job_id,clock_in,notes,latitude)
			SELECT u.id,j.id,'2020-01-01 08:00Z','original',41 FROM users u JOIN jobs j USING(company_id)`); err != nil {
		t.Fatal(err)
	}
	if err := db.CheckMigrationSource(ctx); err != nil {
		t.Fatalf("single open entry on archived Job: %v", err)
	}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO time_entries(user_id,company_id,clock_in,is_manual)
		SELECT id,company_id,'2020-01-01 09:00Z',true FROM users`); err != nil {
		t.Fatal(err)
	}
	snapshot := func() string {
		t.Helper()
		var state string
		mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT jsonb_build_array(
			(SELECT jsonb_agg(m ORDER BY name) FROM schema_migrations m),
			(SELECT jsonb_agg(i ORDER BY id) FROM invoices i),
			(SELECT jsonb_agg(e ORDER BY id) FROM time_entries e))::text`), &state)
		return state
	}
	before := snapshot()
	blocked := func(step string, err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), "multiple recorded active entries") {
			t.Fatalf("%s: expected explicit Time Entry review, got %v", step, err)
		}
		if snapshot() != before {
			t.Fatalf("%s changed the ledger, legacy Invoices or Time Entries", step)
		}
	}
	blocked("source inspection", db.CheckMigrationSource(ctx))
	blocked("candidate upgrade", db.Migrate(ctx, MigrationFS()))
	blocked("settlement-only upgrade", db.Migrate(ctx, settlementMigrationFS(t)))

	// Exercise the locked recheck independently of the early runner guard.
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	err = db.materializeLegacyTenancy(ctx, tx)
	var locked bool
	mustMigrationScan(t, tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM pg_locks WHERE pid=pg_backend_pid()
		AND relation='time_entries'::regclass AND mode='AccessExclusiveLock' AND granted)`), &locked)
	if !locked {
		t.Fatal("042 recheck did not hold the Time Entry lock")
	}
	if rollbackErr := tx.Rollback(ctx); rollbackErr != nil {
		t.Fatal(rollbackErr)
	}
	blocked("locked 042 recheck", err)
}

func TestTimeEntryPreflightAllowsOpenEndedVoidAfter085(t *testing.T) {
	db := workflowUpgradeFixture(t, "999_")
	ctx := context.Background()
	seedCommentAdministrator(t, db)
	if _, err := db.Pool.Exec(ctx, `
		INSERT INTO time_entries(company_id,user_id,clock_in,voided_at)
			SELECT company_id,id,'2020-01-01 08:00Z','2020-01-01 09:00Z' FROM users WHERE email='protected@test';
		INSERT INTO time_entries(company_id,user_id,clock_in)
			SELECT company_id,id,'2020-01-01 10:00Z' FROM users WHERE email='protected@test'`); err != nil {
		t.Fatal(err)
	}
	if err := db.CheckMigrationSource(ctx); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx, MigrationFS()); err != nil {
		t.Fatal(err)
	}
	var retained bool
	mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT count(*)=2 AND count(voided_at)=1
		FROM time_entries WHERE clock_out IS NULL`), &retained)
	if !retained {
		t.Fatal("expected both the Void and the current clock without a clock-out")
	}
}
