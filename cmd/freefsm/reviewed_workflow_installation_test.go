package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/freefsm-project/freefsm/internal/database"
)

func exportWorkflowInventory(t *testing.T, binary string, env []string) []byte {
	t.Helper()
	path := filepath.Join(t.TempDir(), "inventory.json")
	if out, err := runInstallationCLI(binary, env, "", "-workflow-preflight", path); err != nil {
		t.Fatalf("workflow inventory: %v: %s", err, out)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// Explicit choices for the seed IDs common to both synthetic sources.
func syntheticWorkflowMappings() map[string]string {
	return map[string]string{
		"1": "job:new", "2": "job:pending", "3": "job:in_progress", "4": "job:completed", "5": "job:canceled",
		"6": "invoice:draft", "7": "invoice:sent", "10": "invoice:void", "20": "invoice:invoiced",
		"11": "estimate:draft", "12": "estimate:sent", "13": "estimate:accepted", "14": "estimate:rejected",
		"15": "project:new", "16": "project:in_progress", "17": "project:pending", "18": "project:completed", "19": "project:canceled",
	}
}

func TestReviewedWorkflowRejectsJobReferencingInvoiceStatus(t *testing.T) {
	for _, mode := range []struct {
		name string
		args []string
	}{{"explicit", []string{"-migrate"}}, {"startup", nil}} {
		t.Run(mode.name, func(t *testing.T) {
			binary, env, db := installationFixture(t)
			installMigrationSource(t, db, "042_")
			// 044 would redirect the Invoice to 7, then delete 8. The legacy
			// Job foreign key would silently set the other reference to NULL.
			if _, err := db.Exec(context.Background(), `INSERT INTO companies(id,name,slug) VALUES(10910,'Legacy company','legacy-company');
				UPDATE company_settings SET company_id=10910,business_name='Legacy company',timezone='UTC';
				INSERT INTO customers(id,company_id,display_name) VALUES(10911,10910,'Legacy customer');
				INSERT INTO jobs(id,company_id,customer_id,job_type,status_id) VALUES(10912,10910,10911,'Service',8);
				INSERT INTO invoices(id,company_id,customer_id,invoice_number,title,status_id,line_items)
				VALUES(10913,10910,10911,1,'Legacy invoice',8,'[{"title":"Work","quantity":1,"unit_price":100}]')`); err != nil {
				t.Fatal(err)
			}
			if migrationSnapshot(t, db, `SELECT (count(*)=1 AND count(*) FILTER (WHERE company_id=10910)=1)::text FROM company_settings`) != "true" {
				t.Fatal("expected exactly one settings row for the legacy company")
			}
			const links = `SELECT EXISTS(SELECT FROM jobs j JOIN invoices i ON i.status_id=j.status_id
				JOIN statuses s ON s.id=j.status_id JOIN status_workflows w ON w.id=s.workflow_id
				WHERE j.id=10912 AND i.id=10913 AND s.id=8 AND w.object_type='invoice')::text`
			if migrationSnapshot(t, db, links) != "true" {
				t.Fatal("missing shared Invoice Status reference")
			}
			ledger := migrationSnapshot(t, db, migrationLedger)
			var review database.WorkflowPreflight
			if err := json.Unmarshal(exportWorkflowInventory(t, binary, env), &review); err != nil {
				t.Fatal(err)
			}
			review.Mappings = syntheticWorkflowMappings()
			review.Mappings["8"], review.Mappings["9"] = "invoice:sent", "invoice:sent"
			data, err := json.Marshal(review)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(t.TempDir(), "review.json")
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			state := t.TempDir()
			env = append(env, "FREEFSM_WORKFLOW_MAPPING_FILE="+path, "FREEFSM_STATE_DIR="+state, "FREEFSM_ADDR=invalid-address")
			out, err := runInstallationCLI(binary, env, "", mode.args...)
			if err == nil || !bytes.Contains(out, []byte("workflow")) || !bytes.Contains(out, []byte("reference")) {
				t.Errorf("expected workflow reference refusal: %v: %s", err, out)
			}
			if !admissionClosed(state) {
				t.Error("admission open after workflow reference refusal")
			}
			if migrationSnapshot(t, db, migrationLedger) != ledger {
				t.Error("migration checkpoint committed before workflow reference refusal")
			}
			if migrationSnapshot(t, db, links) != "true" {
				t.Error("Job or Invoice lost its original Status reference")
			}
		})
	}
}

func TestReviewedWorkflowMigrationModes(t *testing.T) {
	binary, env, source := installationFixture(t)
	installMigrationSource(t, source, "044_")
	ctx := context.Background()
	// Synthetic 043 source. The hidden marker exercises reference replacement,
	// without claiming an old product performed a conversion.
	seedReviewedAccounts(t, source)
	if _, err := source.Exec(ctx, `INSERT INTO customers(id,company_id,display_name) SELECT 10902,id,'Original customer' FROM companies;
		INSERT INTO statuses(id,company_id,workflow_id,name,sort_order)
		SELECT 10903,company_id,id,'Payment complete',9 FROM status_workflows WHERE object_type='invoice';
		INSERT INTO invoices(id,company_id,customer_id,invoice_number,title,status_id,line_items,conversion_hidden_at)
		SELECT n.id,c.id,10902,n.number,n.title,10903,'[{"title":"Work","quantity":1,"unit_price":100}]',n.hidden
		FROM companies c CROSS JOIN (VALUES
			(10904,101,'Active',NULL::timestamptz),(10905,102,'Hidden','2020-01-03 12:00:00+00'::timestamptz)
		) n(id,number,title,hidden);
		INSERT INTO activity_logs(company_id,actor_id,object_type,object_id,action,metadata)
		SELECT id,10901,'invoice',10904,'invoice_created','{"status_id":10903}' FROM companies;
		UPDATE company_settings SET next_invoice_number=103`); err != nil {
		t.Fatal(err)
	}
	sourceFile := seedReviewedFile(t, source, env)
	const facts = `SELECT jsonb_build_array(
		(SELECT jsonb_agg(jsonb_build_array(id,company_id,object_type,object_id,original_name,stored_name,
			mime_type,file_size,uploaded_by,created_at) ORDER BY id) FROM files),
		(SELECT jsonb_agg(jsonb_build_array(id,company_id,customer_id,invoice_number,title,line_items,
			settlement_state,deleted_at,conversion_hidden_at,created_at,updated_at) ORDER BY id) FROM invoices),
		(SELECT jsonb_agg(jsonb_build_array(id,company_id,actor_id,object_type,object_id,action,metadata,created_at)
			ORDER BY id) FROM activity_logs),
		(SELECT jsonb_agg(jsonb_build_array(id,company_id,next_invoice_number) ORDER BY id) FROM company_settings)
	)::text`
	const original = `SELECT (count(*)=2 AND count(conversion_hidden_at)=1
		AND bool_and(status_id=10903 AND settlement_state='unpaid')
		AND EXISTS (SELECT FROM statuses WHERE id=7 AND name='Sent')
		AND (SELECT count(*) FROM activity_logs)=1)::text FROM invoices`
	if migrationSnapshot(t, source, original) != "true" {
		t.Fatal("missing original duplicate Status references or Activity")
	}
	before, ledger := migrationSnapshot(t, source, facts), migrationSnapshot(t, source, migrationLedger)
	inventory := exportWorkflowInventory(t, binary, env)
	var review database.WorkflowPreflight
	if err := json.Unmarshal(inventory, &review); err != nil {
		t.Fatal(err)
	}
	// 042 removed 8 and 9. The custom label on 10903 conveys no settlement.
	review.Mappings = syntheticWorkflowMappings()
	review.Mappings["10903"] = "invoice:sent"
	data, err := json.MarshalIndent(review, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "review.json")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(t.TempDir(), "source.dump")
	if out, err := exec.Command("pg_dump", "--format=custom", "--file", archive, "--dbname", source.Config().ConnString()).CombinedOutput(); err != nil {
		t.Fatalf("dump source: %v: %s", err, out)
	}
	migrations, err := fs.Glob(database.MigrationFS(), "*.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("FREEFSM_INSTALLATION_BINARY", binary)
	for _, mode := range []string{"explicit", "startup"} {
		t.Run(mode, func(t *testing.T) {
			_, env, db := installationFixture(t)
			if out, err := exec.Command("pg_restore", "--exit-on-error", "--no-owner", "--no-privileges", "--dbname", db.Config().ConnString(), archive).CombinedOutput(); err != nil {
				t.Fatalf("restore source: %v: %s", err, out)
			}
			cloneReviewedFile(t, db, env, sourceFile)
			if !bytes.Equal(exportWorkflowInventory(t, binary, env), inventory) || migrationSnapshot(t, db, original) != "true" ||
				migrationSnapshot(t, db, facts) != before || migrationSnapshot(t, db, migrationLedger) != ledger {
				t.Fatal("clone differs from reviewed source")
			}
			var completed, reviewedAt, firstSlots string
			for pass := 1; pass <= 2; pass++ {
				runEnv := env
				if pass == 1 {
					runEnv = append(env, "FREEFSM_WORKFLOW_MAPPING_FILE="+path)
				}
				if mode == "startup" {
					if !t.Run("serve", func(t *testing.T) { startInstallationHTTP(t, binary, runEnv) }) {
						return
					}
				} else if out, err := runInstallationCLI(binary, runEnv, "", "-migrate"); err != nil || !bytes.Contains(out, []byte("database migrations applied")) {
					t.Fatalf("migration pass %d: %v: %s", pass, err, out)
				}
				if migrationSnapshot(t, db, facts) != before {
					t.Fatal("changed File, Invoice, Activity or number counter")
				}
				const redirected = `SELECT (count(*)=2 AND bool_and(i.status_id=7 AND s.category_key='invoice:sent')
					AND NOT EXISTS (SELECT FROM statuses WHERE id=10903)
					AND NOT EXISTS (SELECT FROM invoice_payments)
					AND NOT EXISTS (SELECT FROM payment_invoice_allocations))::text
					FROM invoices i JOIN statuses s ON s.id=i.status_id`
				if migrationSnapshot(t, db, redirected) != "true" {
					t.Fatal("expected both references redirected to 7 without settlement")
				}
				// Existing manual identities must survive in both modes. New derived
				// slots need stable identities within each installation.
				const slots = `SELECT jsonb_agg(jsonb_build_array(id,category_key) ORDER BY category_key)::text
					FROM statuses WHERE category_key LIKE 'invoice:%' HAVING count(*)=6 AND bool_and(is_category_default)
					AND count(*) FILTER (WHERE (id,category_key) IN ((6,'invoice:draft'),(7,'invoice:sent'),
						(10,'invoice:void'),(20,'invoice:invoiced')))=4
					AND array_agg(category_key ORDER BY category_key COLLATE "C")=ARRAY['invoice:draft','invoice:invoiced',
						'invoice:paid','invoice:partially_paid','invoice:sent','invoice:void']`
				currentSlots := migrationSnapshot(t, db, slots)
				if pass == 1 {
					firstSlots = currentSlots
				} else if currentSlots != firstSlots {
					t.Fatal("rerun changed Invoice slot identities")
				}
				const pending = `SELECT (NOT ready AND NOT fresh_install
					AND EXISTS (SELECT FROM users WHERE id=10901 AND role='admin' AND authorization_role_id IS NULL)
					AND (SELECT count(*)=3 AND count(authorization_role_id)=0 FROM users)
					AND NOT EXISTS (SELECT FROM authorization_reviews)
					AND NOT EXISTS (SELECT FROM authorization_grants g JOIN authorization_roles r ON r.id=g.role_id WHERE NOT r.protected)
					)::text FROM authorization_state`
				if migrationSnapshot(t, db, pending) != "true" {
					t.Fatal("workflow review changed pending authorization")
				}
				var preserved bool
				if err := db.QueryRow(ctx, `SELECT count(*)=1 AND bool_and(snapshot=$1 AND evidence=$2::jsonb->'evidence'
					AND mappings=$2::jsonb->'mappings') AND (SELECT count(*)=$3 AND jsonb_agg(m) @> $4::jsonb FROM schema_migrations m)
					FROM workflow_migration_evidence`, review.Snapshot, data, len(migrations), ledger).Scan(&preserved); err != nil || !preserved {
					t.Fatalf("review evidence or migration history mismatch: %v", err)
				}
				current := migrationSnapshot(t, db, migrationLedger)
				stamp := migrationSnapshot(t, db, `SELECT reviewed_at::text FROM workflow_migration_evidence`)
				if pass == 2 && (current != completed || stamp != reviewedAt) {
					t.Fatal("rerun changed ledger or review timestamp")
				}
				completed, reviewedAt = current, stamp
			}
			for _, statement := range []string{"UPDATE workflow_migration_evidence SET mappings='{}'", "DELETE FROM workflow_migration_evidence", "TRUNCATE workflow_migration_evidence"} {
				if _, err := db.Exec(ctx, statement); err == nil || !strings.Contains(err.Error(), "workflow migration evidence is immutable") {
					t.Fatalf("expected immutable workflow evidence: %v", err)
				}
			}
			checkReviewedFileAccess(t, binary, env, db)
		})
	}
}
