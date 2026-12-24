package database

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

func TestWorkflowReviewRejectsDanglingReferenceAndPreservesUnknown(t *testing.T) {
	db := workflowUpgradeFixture(t)
	ctx := context.Background()
	// Simulate an inconsistent legacy installation while keeping the named
	// foreign key that migration 058 replaces.
	if _, err := db.Pool.Exec(ctx, `INSERT INTO customers(id,company_id,display_name)
		SELECT 10911,id,'Legacy customer' FROM companies;
		ALTER TABLE jobs DROP CONSTRAINT jobs_status_id_fkey;
		INSERT INTO jobs(id,company_id,customer_id,job_type,status_id)
		SELECT 10912,id,10911,'Service',9007199254740993 FROM companies;
		ALTER TABLE jobs ADD CONSTRAINT jobs_status_id_fkey FOREIGN KEY(status_id)
			REFERENCES statuses(id) ON DELETE SET NULL NOT VALID`); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "review.json")
	t.Setenv("FREEFSM_WORKFLOW_MAPPING_FILE", path)
	writeReview := func() {
		t.Helper()
		review, err := db.WorkflowPreflight(ctx)
		if err != nil {
			t.Fatal(err)
		}
		mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT jsonb_object_agg(s.id::text,
			CASE w.object_type WHEN 'invoice' THEN 'invoice:sent' WHEN 'estimate' THEN 'estimate:estimate'
			ELSE w.object_type||':pending' END) FROM statuses s JOIN status_workflows w ON w.id=s.workflow_id`), &review.Mappings)
		data, err := json.Marshal(review)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	writeReview()
	before := historyLedger(t, db)
	if err := db.Migrate(ctx, MigrationFS()); err == nil || !strings.Contains(err.Error(), "reference 9007199254740993") {
		t.Fatalf("expected dangling reference refusal, got %v", err)
	}
	if !slices.Equal(before, historyLedger(t, db)) {
		t.Fatal("migration committed despite dangling Status reference")
	}
	if tag, err := db.Pool.Exec(ctx, `UPDATE jobs SET status_id=NULL WHERE id=10912 AND status_id=9007199254740993`); err != nil || tag.RowsAffected() != 1 {
		t.Fatalf("expected original dangling link before fixture correction: %v", err)
	}
	writeReview()
	if err := db.Migrate(ctx, MigrationFS()); err != nil {
		t.Fatal(err)
	}
	var unknown bool
	mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT status_id IS NULL FROM jobs WHERE id=10912`), &unknown)
	if !unknown {
		t.Fatal("migration assigned a Status to an unknown Job reference")
	}
}

func TestWorkflowReviewRejectsAmbiguousMappings(t *testing.T) {
	const mappings = `"mappings":{`
	for _, tc := range []struct{ name, find, replacement string }{
		{"duplicate_status_id", mappings, `"mappings":{"9007199254740993":"job:completed",`},
		{"duplicate_mappings_object", mappings, `"mappings":{"9007199254740993":"job:completed"},"mappings":{`},
		{"folded_field", mappings, `"MAPPINGS":{},"mappings":{`},
		{"escaped_status_id", mappings, `"mappings":{"\u0039007199254740993":"job:completed",`},
		{"nested_evidence", `"id":9007199254740993`, `"i\u0064":1,"id":9007199254740993`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := workflowUpgradeFixture(t, "042_")
			ctx := context.Background()
			if _, err := db.Pool.Exec(ctx, `INSERT INTO statuses(id,workflow_id,name)
				SELECT 9007199254740993,id,'Awaiting parts' FROM status_workflows WHERE object_type='job'`); err != nil {
				t.Fatal(err)
			}
			review, err := db.WorkflowPreflight(ctx)
			if err != nil {
				t.Fatal(err)
			}
			mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT jsonb_object_agg(s.id::text,
				CASE w.object_type WHEN 'invoice' THEN 'invoice:sent' WHEN 'estimate' THEN 'estimate:estimate'
				ELSE w.object_type||':pending' END) FROM statuses s JOIN status_workflows w ON w.id=s.workflow_id`), &review.Mappings)
			data, err := json.Marshal(review)
			if err != nil {
				t.Fatal(err)
			}
			// A last-key-wins decoder would see a complete, matching review.
			ambiguous := strings.Replace(string(data), tc.find, tc.replacement, 1)
			if ambiguous == string(data) || !json.Valid([]byte(ambiguous)) {
				t.Fatal("failed to construct ambiguous workflow review")
			}
			path := filepath.Join(t.TempDir(), "review.json")
			if err := os.WriteFile(path, []byte(ambiguous), 0600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("FREEFSM_WORKFLOW_MAPPING_FILE", path)
			before := historyLedger(t, db)
			if err := db.Migrate(ctx, MigrationFS()); err == nil || !strings.Contains(err.Error(), "workflow review") {
				t.Errorf("expected ambiguous workflow review refusal, got %v", err)
			}
			if !slices.Equal(before, historyLedger(t, db)) {
				t.Fatal("ambiguous review allowed a migration checkpoint to commit")
			}
			if tc.name == "nested_evidence" {
				formatted, err := json.MarshalIndent(review, "", "  ")
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, formatted, 0600); err != nil {
					t.Fatal(err)
				}
				if err := db.Migrate(ctx, MigrationFS()); err != nil {
					t.Fatalf("reformatted review with bigint identity: %v", err)
				}
			}
		})
	}
}

func TestWorkflowReviewRejectsConcurrentChanges(t *testing.T) {
	for _, tc := range []struct{ name, cutoff, table, change string }{
		{"definition", "042_", "companies", `UPDATE statuses SET name='Changed during review' WHERE id=(SELECT min(id) FROM statuses)`},
		{"reference", "044_", "statuses", `UPDATE jobs SET status_id=NULL`},
		{"empty", "044_", "statuses", `DELETE FROM statuses`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := workflowUpgradeFixture(t, tc.cutoff)
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			if _, err := db.Pool.Exec(ctx, `INSERT INTO customers(display_name,company_id)
				VALUES('Original',(SELECT min(id) FROM companies));
				INSERT INTO jobs(customer_id,company_id,job_type,status_id)
				SELECT id,company_id,'Service',(SELECT min(s.id) FROM statuses s JOIN status_workflows w
					ON w.id=s.workflow_id WHERE w.object_type='job') FROM customers`); err != nil {
				t.Fatal(err)
			}
			review, err := db.WorkflowPreflight(ctx)
			if err != nil {
				t.Fatal(err)
			}
			mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT jsonb_object_agg(s.id::text,
				CASE w.object_type WHEN 'invoice' THEN 'invoice:sent' WHEN 'estimate' THEN 'estimate:estimate'
				ELSE w.object_type||':pending' END) FROM statuses s JOIN status_workflows w ON w.id=s.workflow_id`), &review.Mappings)
			data, err := json.Marshal(review)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(t.TempDir(), "review.json")
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("FREEFSM_WORKFLOW_MAPPING_FILE", path)
			before := historyLedger(t, db)
			writer, err := db.Pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer writer.Rollback(context.Background())
			if _, err := writer.Exec(ctx, `LOCK TABLE `+tc.table+` IN ROW EXCLUSIVE MODE`); err != nil {
				t.Fatal(err)
			}
			if _, err := writer.Exec(ctx, tc.change); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- db.Migrate(ctx, MigrationFS()) }()
			for {
				var waiting bool
				mustMigrationScan(t, writer.QueryRow(ctx, `SELECT EXISTS(SELECT FROM pg_locks WHERE relation=$1::text::regclass
					AND NOT granted AND pg_backend_pid()=ANY(pg_blocking_pids(pid)))`, tc.table), &waiting)
				if waiting {
					break
				}
				select {
				case err := <-done:
					t.Fatalf("migration returned before cutover: %v", err)
				case <-time.After(10 * time.Millisecond):
				}
			}
			if err := writer.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			if err := <-done; err == nil || !strings.Contains(err.Error(), "workflow review is stale") {
				t.Fatalf("expected stale review refusal, got %v", err)
			}
			if !slices.Equal(before, historyLedger(t, db)) {
				t.Fatal("committed a checkpoint using stale approval")
			}
		})
	}
}

func TestWorkflowUpgradeRequiresReviewedMeanings(t *testing.T) {
	// The production migration runner must stop before interpreting even familiar
	// labels. Existing values are evidence, never reviewed lifecycle meanings.
	db := workflowUpgradeFixture(t)
	ctx := context.Background()
	if err := db.Migrate(ctx, MigrationFS()); err == nil {
		t.Fatal("unreviewed legacy status was silently mapped")
	}
	var name string
	if err := db.Pool.QueryRow(ctx, `SELECT name FROM statuses WHERE name='Completed'`).Scan(&name); err != nil || name != "Completed" {
		t.Fatalf("legacy evidence changed: %q %v", name, err)
	}
	inventory, err := db.WorkflowPreflight(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := db.Pool.Query(ctx, `SELECT s.id,w.object_type FROM statuses s JOIN status_workflows w ON w.id=s.workflow_id`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var sid int64
		var typ string
		if err = rows.Scan(&sid, &typ); err != nil {
			t.Fatal(err)
		}
		inventory.Mappings[fmt.Sprint(sid)] = map[string]string{"job": "job:pending", "project": "project:pending", "estimate": "estimate:estimate", "invoice": "invoice:invoiced"}[typ]
	}
	rows.Close()
	var id int64
	if err = db.Pool.QueryRow(ctx, `SELECT id FROM statuses WHERE name='Completed'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	// Deliberately contrary to the label: the explicit review controls meaning.
	inventory.Mappings[fmt.Sprint(id)] = "job:pending"
	data, err := json.Marshal(inventory)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "review.json")
	if err = os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FREEFSM_WORKFLOW_MAPPING_FILE", path)
	// A copied snapshot must not authorize a different set of evidence.
	altered := inventory
	altered.Evidence = json.RawMessage(`{"statuses":[],"workflows":[],"references":[]}`)
	edited, err := json.Marshal(altered)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, edited, 0600); err != nil {
		t.Fatal(err)
	}
	if err = db.Migrate(ctx, MigrationFS()); err == nil || !strings.Contains(err.Error(), "workflow review is stale") {
		t.Fatalf("altered evidence with original snapshot: %v", err)
	}
	if err = os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err = db.Migrate(ctx, MigrationFS()); err != nil {
		t.Fatal(err)
	}
	var category string
	if err = db.Pool.QueryRow(ctx, `SELECT category_key FROM statuses WHERE id=$1`, id).Scan(&category); err != nil || category != "job:pending" {
		t.Fatalf("review ignored: %s %v", category, err)
	}
}

func TestWorkflowPreflightStopsBeforeLegacySettlementRewrites(t *testing.T) {
	dsn := os.Getenv("FREEFSM_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set FREEFSM_TEST_DATABASE_URL")
	}
	db, ctx := migrationDatabaseThrough041(t, dsn)
	invoice := seedLegacySettlement(t, ctx, db, `[]`, `[]`, "Paid")
	if err := db.Migrate(ctx, MigrationFS()); err == nil {
		t.Fatal("unreviewed upgrade accepted")
	}
	var applied bool
	if err := db.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE name='042_normalized_invoice_settlement')`).Scan(&applied); err != nil || applied {
		t.Fatalf("legacy rewrite ran before review: %v %v", applied, err)
	}
	inventory, err := db.WorkflowPreflight(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := db.Pool.Query(ctx, `SELECT s.id,w.object_type FROM statuses s JOIN status_workflows w ON w.id=s.workflow_id`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id int64
		var typ string
		if err = rows.Scan(&id, &typ); err != nil {
			t.Fatal(err)
		}
		inventory.Mappings[fmt.Sprint(id)] = map[string]string{"job": "job:pending", "project": "project:pending", "estimate": "estimate:estimate", "invoice": "invoice:void"}[typ]
	}
	rows.Close()
	data, err := json.Marshal(inventory)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "review.json")
	if err = os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FREEFSM_WORKFLOW_MAPPING_FILE", path)
	if err = db.Migrate(ctx, MigrationFS()); err != nil {
		t.Fatal(err)
	}
	var category string
	if err = db.Pool.QueryRow(ctx, `SELECT s.category_key FROM invoices i JOIN statuses s ON s.id=i.status_id WHERE i.id=$1`, invoice).Scan(&category); err != nil || category != "invoice:void" {
		t.Fatalf("legacy Paid label overrode review: %s %v", category, err)
	}
}

func workflowUpgradeFixture(t *testing.T, cutoffs ...string) *DB {
	t.Helper()
	dsn := os.Getenv("FREEFSM_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set FREEFSM_TEST_DATABASE_URL")
	}
	root, err := Connect(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("workflow_upgrade_%d", time.Now().UnixNano())
	if _, err = root.Pool.Exec(context.Background(), `CREATE SCHEMA `+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Pool.Exec(context.Background(), `DROP SCHEMA `+schema+` CASCADE`); root.Close() })
	db, err := Connect(context.Background(), statusMigrationDSN(t, dsn, schema))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	all := MigrationFS()
	cutoff := "044_"
	if len(cutoffs) > 0 {
		cutoff = cutoffs[0]
	}
	old := fstest.MapFS{}
	entries, err := fs.ReadDir(all, ".")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() < cutoff {
			b, err := fs.ReadFile(all, e.Name())
			if err != nil {
				t.Fatal(err)
			}
			old[e.Name()] = &fstest.MapFile{Data: b}
		}
	}
	if err := db.Migrate(context.Background(), old); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestWorkflowOneShotReviewedUpgradeBeforeDefinitionSeeds(t *testing.T) {
	for _, cutoff := range []string{"032_", "013_"} {
		t.Run(cutoff, func(t *testing.T) {
			db := workflowUpgradeFixture(t, cutoff)
			ctx := context.Background()
			var workflow, custom, customer, job int64
			mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT id FROM status_workflows WHERE object_type='job' LIMIT 1`), &workflow)
			mustMigrationScan(t, db.Pool.QueryRow(ctx, `INSERT INTO statuses(workflow_id,name) VALUES($1,'Legacy dispatch meaning') RETURNING id`, workflow), &custom)
			mustMigrationScan(t, db.Pool.QueryRow(ctx, `INSERT INTO customers(display_name) VALUES('Legacy workflow customer') RETURNING id`), &customer)
			mustMigrationScan(t, db.Pool.QueryRow(ctx, `INSERT INTO jobs(customer_id,job_type,status_id) VALUES($1,'Legacy recorded work',$2) RETURNING id`, customer, custom), &job)
			inventory, err := db.WorkflowPreflight(ctx)
			if err != nil {
				t.Fatal(err)
			}
			rows, err := db.Pool.Query(ctx, `SELECT s.id,w.object_type FROM statuses s JOIN status_workflows w ON w.id=s.workflow_id`)
			if err != nil {
				t.Fatal(err)
			}
			for rows.Next() {
				var id int64
				var typ string
				if err = rows.Scan(&id, &typ); err != nil {
					t.Fatal(err)
				}
				inventory.Mappings[fmt.Sprint(id)] = map[string]string{"job": "job:pending", "project": "project:pending", "estimate": "estimate:estimate", "invoice": "invoice:void"}[typ]
			}
			if err = rows.Err(); err != nil {
				t.Fatal(err)
			}
			rows.Close()
			data, err := json.Marshal(inventory)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(t.TempDir(), "review.json")
			if err = os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("FREEFSM_WORKFLOW_MAPPING_FILE", path)
			if _, err = db.Pool.Exec(ctx, `UPDATE statuses SET name='Unreviewed change' WHERE id=$1`, custom); err != nil {
				t.Fatal(err)
			}
			if err = db.Migrate(ctx, MigrationFS()); err == nil {
				t.Fatal("stale review was accepted")
			}
			var applied bool
			mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE name='032_invoice_invoiced_status')`), &applied)
			if applied {
				t.Fatal("stale review applied an intervening migration")
			}
			if _, err = db.Pool.Exec(ctx, `UPDATE statuses SET name='Legacy dispatch meaning' WHERE id=$1`, custom); err != nil {
				t.Fatal(err)
			}
			if err = db.Migrate(ctx, MigrationFS()); err != nil {
				t.Fatalf("one-shot reviewed upgrade: %v", err)
			}
			var selected, owner int64
			var category string
			mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT j.status_id,j.customer_id,s.category_key FROM jobs j JOIN statuses s ON s.id=j.status_id WHERE j.id=$1`, job), &selected, &owner, &category)
			if selected != custom || owner != customer || category != "job:pending" {
				t.Fatalf("record facts changed: %d %d %s", selected, owner, category)
			}
			var preserved bool
			mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT evidence=$1::jsonb FROM workflow_migration_evidence WHERE snapshot=$2`, inventory.Evidence, inventory.Snapshot), &preserved)
			if !preserved {
				t.Fatal("original reviewed evidence was rewritten")
			}
			var slots int
			mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT count(DISTINCT category_key) FROM statuses WHERE category_key LIKE 'invoice:%'`), &slots)
			if slots != 6 {
				t.Fatalf("fixed Invoice slots=%d", slots)
			}
			t.Setenv("FREEFSM_WORKFLOW_MAPPING_FILE", "")
			if err = db.Migrate(ctx, MigrationFS()); err != nil {
				t.Fatalf("restart: %v", err)
			}
		})
	}
}

func settlementMigrationFS(t *testing.T) fs.FS {
	t.Helper()
	out := fstest.MapFS{}
	all := MigrationFS()
	entries, err := fs.ReadDir(all, ".")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() < "044_" {
			b, err := fs.ReadFile(all, e.Name())
			if err != nil {
				t.Fatal(err)
			}
			out[e.Name()] = &fstest.MapFile{Data: b}
		}
	}
	return out
}
