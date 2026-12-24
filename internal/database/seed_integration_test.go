package database

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/freefsm-project/freefsm/internal/ent"
	"github.com/jackc/pgx/v5/stdlib"
)

func seedFixture(t *testing.T) (*DB, *ent.Client, int64) {
	t.Helper()
	dsn := os.Getenv("FREEFSM_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set FREEFSM_TEST_DATABASE_URL")
	}
	ctx := context.Background()
	admin, err := Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("freefsm_seed_%d", time.Now().UnixNano())
	if _, err = admin.Pool.Exec(ctx, `CREATE SCHEMA `+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.Pool.Exec(ctx, `DROP SCHEMA `+schema+` CASCADE`)
		admin.Close()
	})
	schemaDSN := migrationSearchPath(t, dsn, schema)
	db, err := Connect(ctx, schemaDSN)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if err = db.Migrate(ctx, MigrationFS()); err != nil {
		t.Fatal(err)
	}
	var companyID int64
	mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT company_id FROM company_settings`), &companyID)
	if _, err = db.Pool.Exec(ctx, `INSERT INTO users(id,company_id,email,password_hash,name,role) VALUES(51001,$1,'seed-admin@example.test','$2a$10$abcdefghijklmnopqrstuu1234567890123456789012345678901','Seed Admin','admin')`, companyID); err != nil {
		t.Fatal(err)
	}

	cfg := db.Pool.Config().ConnConfig.Copy()
	cfg.RuntimeParams["application_name"] = schema
	schemaDB := stdlib.OpenDB(*cfg)
	t.Cleanup(func() { _ = schemaDB.Close() })
	client := ent.NewClient(ent.Driver(entsql.OpenDB(dialect.Postgres, schemaDB)))
	t.Cleanup(func() { _ = client.Close() })
	return db, client, companyID
}

func TestSeedTimeEntriesFollowProtectedAdministratorAfterReassignment(t *testing.T) {
	ctx := context.Background()
	db, client, companyID := seedFixture(t)
	// Replace the bootstrap Administrator without changing either recorded label.
	if _, err := db.Pool.Exec(ctx, `INSERT INTO users(id,company_id,email,password_hash,name,role,authorization_role_id)
		SELECT 51002,company_id,'replacement@example.test',password_hash,'Replacement','tech',1
		FROM users WHERE id=51001`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `UPDATE users SET authorization_role_id=4 WHERE id=51001`); err != nil {
		t.Fatal(err)
	}
	if err := Seed(ctx, client); err != nil {
		t.Fatalf("seed: %v", err)
	}
	var total, replacement, former int
	mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT count(*),
		count(*) FILTER (WHERE user_id=51002 AND company_id=$1),
		count(*) FILTER (WHERE user_id=51001) FROM time_entries`, companyID), &total, &replacement, &former)
	if total != 5 || replacement != 5 || former != 0 {
		t.Errorf("seeded Time Entries: total=%d current Administrator=%d former Administrator=%d, want 5, 5, 0", total, replacement, former)
	}
}

func TestConcurrentSeedsWaitForAdministratorReassignment(t *testing.T) {
	db, client, companyID := seedFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	writer, err := db.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	results := make(chan error, 2)
	pending := 0
	defer func() {
		cancel()
		cleanup, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		_ = writer.Rollback(cleanup)
		for pending > 0 {
			select {
			case <-results:
				pending--
			case <-cleanup.Done():
				t.Errorf("%d seed attempts did not exit during cleanup", pending)
				return
			}
		}
	}()

	// The users trigger holds the authorization lock until this transaction ends.
	if _, err := writer.Exec(ctx, `INSERT INTO users(id,company_id,email,password_hash,name,role,authorization_role_id)
		SELECT 51002,company_id,'replacement@example.test',password_hash,'Replacement','tech',1
		FROM users WHERE id=51001`); err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Exec(ctx, `UPDATE users SET authorization_role_id=4 WHERE id=51001`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		pending++
		go func() { results <- Seed(ctx, client) }()
	}

	// Identify only this fixture's Ent connections, even with other schemas active.
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		var waiting int
		mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity
			WHERE application_name=current_schema() AND wait_event='advisory'
			AND $1::integer=ANY(pg_blocking_pids(pid))`, writer.Conn().PgConn().PID()), &waiting)
		if waiting == 2 {
			break
		}
		select {
		case err := <-results:
			pending--
			t.Fatalf("seed returned before reassignment committed: %v", err)
		case <-ctx.Done():
			t.Fatalf("only %d seeds blocked on reassignment: %v", waiting, ctx.Err())
		case <-tick.C:
		}
	}
	if err := writer.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	var successes, refusals int
	for pending > 0 {
		select {
		case err := <-results:
			pending--
			switch {
			case err == nil:
				successes++
			case strings.Contains(err.Error(), "already has 5 customer(s)"):
				refusals++
			default:
				t.Fatalf("unexpected seed result: %v", err)
			}
		case <-ctx.Done():
			t.Fatalf("waiting for %d seed results: %v", pending, ctx.Err())
		}
	}
	if successes != 1 || refusals != 1 {
		t.Fatalf("seed successes=%d refusals=%d, want one each", successes, refusals)
	}
	assertSeedDataset(t, ctx, db, companyID, 51002)
}

func assertNoSeedData(t *testing.T, db *DB) {
	t.Helper()
	for _, table := range []string{"customers", "assets", "items", "tags", "projects", "jobs", "tag_links", "estimates", "invoices", "time_entries"} {
		var count int
		mustMigrationScan(t, db.Pool.QueryRow(context.Background(), `SELECT count(*) FROM `+table), &count)
		if count != 0 {
			t.Errorf("%s retained %d demo rows", table, count)
		}
	}
}

func TestSeedRefusesPendingAuthorization(t *testing.T) {
	ctx := context.Background()
	db, client, _ := seedFixture(t)
	// Keep a protected membership present to isolate readiness from Role selection.
	if _, err := db.Pool.Exec(ctx, `UPDATE authorization_state SET ready=false`); err != nil {
		t.Fatal(err)
	}
	if err := Seed(ctx, client); err == nil || !strings.Contains(err.Error(), "authorization review") {
		t.Fatalf("expected pending authorization refusal, got %v", err)
	}
	assertNoSeedData(t, db)
}

func TestSeedRequiresEnabledProtectedAdministratorInCompany(t *testing.T) {
	ctx := context.Background()
	db, client, _ := seedFixture(t)
	// The instance still has an enabled Administrator, but only in another company.
	if _, err := db.Pool.Exec(ctx, `INSERT INTO users(id,company_id,email,password_hash,name,role,authorization_role_id)
		SELECT 51002,company_id+1,'other@example.test',password_hash,'Other','admin',1
		FROM users WHERE id=51001`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `UPDATE users SET is_active=false WHERE id=51001`); err != nil {
		t.Fatal(err)
	}
	if err := Seed(ctx, client); err == nil || !strings.Contains(err.Error(), "enabled protected Administrator") {
		t.Fatalf("expected missing company Administrator refusal, got %v", err)
	}
	assertNoSeedData(t, db)
}

func TestSeedRollsBackLateFailureAndRetriesOnce(t *testing.T) {
	ctx := context.Background()
	db, client, _ := seedFixture(t)
	if _, err := db.Pool.Exec(ctx, `ALTER TABLE time_entries ADD CONSTRAINT reject_last_demo_entry
		CHECK (notes <> 'Routine maintenance day 5')`); err != nil {
		t.Fatal(err)
	}
	if err := Seed(ctx, client); err == nil || !strings.Contains(err.Error(), "reject_last_demo_entry") {
		t.Fatalf("expected final Time Entry refusal, got %v", err)
	}
	assertNoSeedData(t, db)
	if _, err := db.Pool.Exec(ctx, `ALTER TABLE time_entries DROP CONSTRAINT reject_last_demo_entry`); err != nil {
		t.Fatal(err)
	}
	if err := Seed(ctx, client); err != nil {
		t.Fatalf("retry seed: %v", err)
	}
	if err := Seed(ctx, client); err == nil || !strings.Contains(err.Error(), "already has 5 customer(s)") {
		t.Fatalf("expected existing Customer refusal, got %v", err)
	}
	var customers, entries int
	mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM customers),
		(SELECT count(*) FROM time_entries)`), &customers, &entries)
	if customers != 5 || entries != 5 {
		t.Errorf("after retry and repeat: customers=%d Time Entries=%d, want 5 each", customers, entries)
	}
}

func TestSeedAssignsResolvedCompanyToAllCreatedEntitiesIntegration(t *testing.T) {
	ctx := context.Background()
	db, client, companyID := seedFixture(t)
	if err := Seed(ctx, client); err != nil {
		t.Fatalf("seed: %v", err)
	}

	assertSeedDataset(t, ctx, db, companyID, 51001)
}

func assertSeedDataset(t *testing.T, ctx context.Context, db *DB, companyID, adminID int64) {
	t.Helper()
	expected := map[string]int{
		"customers":    5,
		"assets":       8,
		"items":        5,
		"tags":         5,
		"tag_links":    5,
		"projects":     5,
		"jobs":         5,
		"estimates":    5,
		"invoices":     5,
		"time_entries": 5,
	}
	for table, want := range expected {
		var total, owned int
		mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT count(*),count(*) FILTER (WHERE company_id=$1) FROM `+table, companyID), &total, &owned)
		if total != want || owned != want {
			t.Errorf("%s total=%d owned=%d, want %d", table, total, owned, want)
		}
	}
	var seededTimeEntries int
	mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT count(*) FROM time_entries WHERE user_id=$2 AND company_id=$1`, companyID, adminID), &seededTimeEntries)
	if seededTimeEntries != 5 {
		t.Errorf("tenant admin time entries=%d, want 5", seededTimeEntries)
	}
	for _, tc := range []struct {
		table              string
		objectType         string
		wantDistinctStates int
	}{
		{"jobs", "job", 4},
		{"estimates", "estimate", 3},
		{"invoices", "invoice", 2},
	} {
		var resolved, distinctStates int
		mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT count(*),count(DISTINCT s.category_key)
			FROM `+tc.table+` record
			JOIN statuses s ON s.id=record.status_id AND s.company_id=record.company_id
			JOIN status_workflows w ON w.id=s.workflow_id AND w.company_id=record.company_id
			WHERE record.company_id=$1 AND w.object_type=$2`, companyID, tc.objectType), &resolved, &distinctStates)
		if resolved != 5 || distinctStates != tc.wantDistinctStates {
			t.Errorf("%s resolved statuses=%d distinct categories=%d, want 5 and %d", tc.table, resolved, distinctStates, tc.wantDistinctStates)
		}
	}
}
