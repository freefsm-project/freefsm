package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
	"testing/fstest"
	"time"

	"github.com/freefsm-project/freefsm/internal/authorization"
	"github.com/freefsm-project/freefsm/internal/database"
	"github.com/jackc/pgx/v5"
)

// This is a populated migration-runner fixture, not a released installation.
func installMigrationSource(t *testing.T, db *pgx.Conn, before string, omit ...string) {
	t.Helper()
	source := fstest.MapFS{}
	migrations := database.MigrationFS()
	names, err := fs.Glob(migrations, "*.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if name >= before || slices.Contains(omit, name) {
			continue
		}
		data, err := fs.ReadFile(migrations, name)
		if err != nil {
			t.Fatal(err)
		}
		source[name] = &fstest.MapFile{Data: data}
	}
	ctx := context.Background()
	if err := database.RunMigrations(ctx, db.Config().ConnString(), source); err != nil {
		t.Fatal(err)
	}
}

func pendingMigrationInstallation(t *testing.T) (string, []string, *pgx.Conn) {
	t.Helper()
	binary, env, db := installationFixture(t)
	installMigrationSource(t, db, "125_")
	if _, err := db.Exec(context.Background(), `INSERT INTO companies(id,name,slug) VALUES(10901,'Recorded Company','recorded-109');
		INSERT INTO customers(id,company_id,display_name,deleted_at) VALUES(10902,10901,'Archived Customer','2019-01-02');
		INSERT INTO authorization_roles(id,name) VALUES(10903,'Independent Role');
		INSERT INTO authorization_grants(role_id,permission,scope) VALUES(10903,'customer.view','A');
		INSERT INTO authorization_audit(actor_kind,target_type,target_id,channel,action,recorded_at)
			VALUES('anonymous-request','device_pairing',10904,'pairing','user.pairing.start','2020-01-02');
		CREATE SEQUENCE migration_test_worker;
		CREATE FUNCTION observe_migration_test_worker() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN PERFORM nextval('migration_test_worker'); RETURN NULL; END $$;
		CREATE TRIGGER migration_test_worker BEFORE UPDATE OF state ON export_jobs
		FOR EACH STATEMENT EXECUTE FUNCTION observe_migration_test_worker()`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(context.Background(), `INSERT INTO users(id,company_id,name,email,password_hash,role,authorization_role_id)
		VALUES(10905,10901,'Administrator','admin109@example.test',$1,'admin',1),
		(10906,10901,'Reader','reader109@example.test',$1,'dispatcher',10903)`, recoveryOldHash); err != nil {
		t.Fatal(err)
	}
	return binary, env, db
}

func migrationSnapshot(t *testing.T, db *pgx.Conn, query string) string {
	t.Helper()
	var snapshot string
	if err := db.QueryRow(context.Background(), query).Scan(&snapshot); err != nil {
		t.Fatal(err)
	}
	return snapshot
}

const migrationFacts = `SELECT jsonb_build_object(
	'company',(SELECT to_jsonb(c) FROM companies c WHERE id=10901),
	'customer',(SELECT to_jsonb(c) FROM customers c WHERE id=10902),
	'users',(SELECT jsonb_agg(to_jsonb(u) ORDER BY id) FROM users u),
	'roles',(SELECT jsonb_agg(to_jsonb(r) ORDER BY id) FROM authorization_roles r),
	'grants',(SELECT jsonb_agg(to_jsonb(g) ORDER BY role_id,permission,scope) FROM authorization_grants g),
	'settings',(SELECT jsonb_agg(to_jsonb(s) ORDER BY id) FROM company_settings s),
	'audit',(SELECT jsonb_agg(to_jsonb(a) ORDER BY id) FROM authorization_audit a))::text`

const migrationLedger = `SELECT jsonb_agg(to_jsonb(m) ORDER BY name)::text FROM schema_migrations m`

func TestMigrationCLIFromRestoreAndListParents(t *testing.T) {
	for _, parent := range []struct {
		name, before string
		omit         []string
	}{
		{"679411f", "128_", []string{"126_list_state.up.sql"}},
		{"list", "126_online_execution_fence", nil},
	} {
		for _, mode := range []string{"explicit", "startup"} {
			t.Run(parent.name+"/"+mode, func(t *testing.T) {
				binary, env, db := installationFixture(t)
				installMigrationSource(t, db, parent.before, parent.omit...)
				if parent.name == "679411f" {
					var args []string
					if mode == "explicit" {
						args = []string{"-migrate"}
					}
					for _, fault := range []string{"DROP DEFAULT", "SET DEFAULT true"} {
						if _, err := db.Exec(t.Context(), `ALTER TABLE online_save_actions ALTER COLUMN execution_fenced `+fault); err != nil {
							t.Fatal(err)
						}
						out, err := runInstallationCLI(binary, append(env, "FREEFSM_ADDR=invalid-address"), "", args...)
						if err == nil || !bytes.Contains(out, []byte("online_save_actions.execution_fenced")) ||
							migrationSnapshot(t, db, `SELECT (to_regclass('list_states') IS NULL)::text`) != "true" {
							t.Fatalf("%s must stop before list replay: %v: %s", fault, err, out)
						}
					}
					if _, err := db.Exec(t.Context(), `ALTER TABLE online_save_actions ALTER COLUMN execution_fenced SET DEFAULT false`); err != nil {
						t.Fatal(err)
					}
				}
				if parent.name == "679411f" && mode == "explicit" {
					if _, err := db.Exec(t.Context(), `ALTER TABLE online_save_actions RENAME execution_review TO retained_review`); err != nil {
						t.Fatal(err)
					}
					out, err := runInstallationCLI(binary, env, "", "-migrate")
					if err == nil || !bytes.Contains(out, []byte("online_save_actions.execution_review")) ||
						migrationSnapshot(t, db, `SELECT (to_regclass('list_states') IS NULL)::text`) != "true" {
						t.Fatalf("damaged policy schema must stop before list replay: %v: %s", err, out)
					}
					if _, err := db.Exec(t.Context(), `ALTER TABLE online_save_actions RENAME retained_review TO execution_review`); err != nil {
						t.Fatal(err)
					}
				}
				for range 2 {
					if mode == "startup" {
						t.Run("serve", func(t *testing.T) { startInstallationHTTP(t, binary, env) })
					} else if out, err := runInstallationCLI(binary, env, "", "-migrate"); err != nil {
						t.Fatalf("upgrade: %v: %s", err, out)
					}
					if migrationSnapshot(t, db, `SELECT (count(*)=3 AND to_regclass('list_states') IS NOT NULL
					AND (SELECT complete FROM restore_email_policy_import)
					AND EXISTS(SELECT FROM restore_email_policy))::text FROM schema_migrations
					WHERE name IN ('126_list_state','126_online_execution_fence','127_restore_email_policy')`) != "true" {
						t.Fatal("incomplete upgrade or email policy import")
					}
				}
			})
		}
	}
}

func TestWorkflowPreflightAfterRejectedMigration(t *testing.T) {
	binary, env, db := installationFixture(t)
	installMigrationSource(t, db, "044_")
	state := t.TempDir()
	env = append(env, "FREEFSM_STATE_DIR="+state, "FREEFSM_ADDR=invalid-address")
	ledger := migrationSnapshot(t, db, migrationLedger)
	for _, args := range [][]string{{"-migrate"}, nil} {
		out, err := runInstallationCLI(binary, env, "", args...)
		if err == nil || !bytes.Contains(out, []byte("workflow review required before migration 044")) || !admissionClosed(state) {
			t.Fatalf("expected closed workflow cutover: %v: %s", err, out)
		}
		report := filepath.Join(t.TempDir(), "workflow.json")
		if out, err := runInstallationCLI(binary, env, "", "-workflow-preflight", report); err != nil {
			t.Fatalf("workflow review after denial: %v: %s", err, out)
		}
		data, err := os.ReadFile(report)
		var inventory database.WorkflowPreflight
		if err != nil || json.Unmarshal(data, &inventory) != nil || inventory.Snapshot == "" ||
			!bytes.Contains(out, []byte(inventory.Snapshot)) || !admissionClosed(state) || migrationSnapshot(t, db, migrationLedger) != ledger {
			t.Fatal("expected rejected snapshot without admission or migration")
		}
	}
}

func TestMigrationModesRejectDuplicateWorkflowLabelsBeforeSettlement(t *testing.T) {
	checkWorkflowLabelRefusal(t, `INSERT INTO statuses(workflow_id,name)
		SELECT w.id,n.label FROM status_workflows w
		CROSS JOIN (VALUES ('Awaiting parts'),('  awaiting PARTS ')) n(label)
		WHERE w.object_type='job'`, 2, 1, "duplicate case-insensitive labels")
}

func TestMigrationModesRejectMissingDraftBeforeSettlement(t *testing.T) {
	t.Run("estimate", func(t *testing.T) {
		checkWorkflowLabelRefusal(t, `UPDATE statuses SET name='Preliminary'
			WHERE id=11 AND name='Draft'`, 1, 0, "exactly one status named Draft")
	})
	t.Run("invoice", func(t *testing.T) {
		// 043 folds case but does not trim surrounding spaces.
		checkWorkflowLabelRefusal(t, `UPDATE statuses SET name=' Draft '
			WHERE id=6 AND name='Draft'`, 1, 0, "exactly one status named Draft")
	})
}

func TestMigrationModesRejectRetainedBlankLabelBeforeSettlement(t *testing.T) {
	t.Run("job", func(t *testing.T) {
		checkWorkflowLabelRefusal(t, `UPDATE statuses SET name='   '
			WHERE id=1 AND name='New'`, 1, 0, "blank")
	})
	t.Run("invoice", func(t *testing.T) {
		// All Invoice IDs map to Sent in this fixture. Without a preferred
		// label, sort_order=0 makes the blank definition the surviving slot.
		checkWorkflowLabelRefusal(t, `UPDATE statuses SET name='   ',sort_order=0
			WHERE id=7 AND name='Sent'`, 1, 0, "blank")
	})
}

func checkWorkflowLabelRefusal(t *testing.T, change string, affected int64, wantCollisions int, diagnostic string) {
	t.Helper()
	for _, mode := range []struct {
		name string
		args []string
	}{{"explicit", []string{"-migrate"}}, {"startup", nil}} {
		t.Run(mode.name, func(t *testing.T) {
			binary, env, db := installationFixture(t)
			installMigrationSource(t, db, "042_")
			ctx := context.Background()
			if _, err := db.Exec(ctx, `INSERT INTO companies(id,name,slug) VALUES(10910,'Legacy company','legacy-company');
				INSERT INTO customers(id,company_id,display_name) VALUES(10911,10910,'Legacy customer');
				INSERT INTO invoices(invoice_number,title,customer_id,company_id,line_items,payments,status_id)
				SELECT 1,'Source invoice',10911,10910,'[{"title":"Work","quantity":1,"unit_price":100}]',
					'[{"id":"recorded-receipt","amount":25,"method":"cash","date":"2020-01-02"}]',s.id
				FROM statuses s JOIN status_workflows w ON s.workflow_id=w.id
				WHERE w.object_type='invoice' AND s.name='Sent'`); err != nil {
				t.Fatal(err)
			}
			// 005 seeds 14 definitions, 013 adds five, and 032 adds one.
			if migrationSnapshot(t, db, `SELECT count(*)::text FROM statuses`) != "20" {
				t.Fatal("expected 20 seeded definitions")
			}
			// Change labels after linking the Invoice to its original Status.
			result, err := db.Exec(ctx, change)
			if err != nil || result.RowsAffected() != affected {
				t.Fatalf("expected %d changed definitions, got %d: %v", affected, result.RowsAffected(), err)
			}
			var collisions int
			if err := db.QueryRow(ctx, `SELECT count(*) FROM (
				SELECT 1 FROM statuses GROUP BY workflow_id,lower(btrim(name)) HAVING count(*)>1
			) labels`).Scan(&collisions); err != nil {
				t.Fatal(err)
			}
			if collisions != wantCollisions {
				t.Fatalf("expected %d normalized label collisions, got %d", wantCollisions, collisions)
			}
			state := t.TempDir()
			env = append(env, "FREEFSM_STATE_DIR="+state, "FREEFSM_ADDR=invalid-address")
			env = workflowLabelReviewEnv(t, binary, env, db)
			const invoice = `SELECT to_jsonb(i)::text FROM invoices i WHERE title='Source invoice'`
			before, ledger := migrationSnapshot(t, db, invoice), migrationSnapshot(t, db, migrationLedger)
			out, err := runInstallationCLI(binary, env, "", mode.args...)
			if err == nil || !bytes.Contains(out, []byte(diagnostic)) {
				t.Fatalf("expected workflow refusal containing %q: %v: %s", diagnostic, err, out)
			}
			if !admissionClosed(state) {
				t.Error("admission open after workflow refusal")
			}
			if migrationSnapshot(t, db, migrationLedger) != ledger {
				t.Error("migration checkpoint committed before workflow refusal")
			}
			if migrationSnapshot(t, db, invoice) != before {
				t.Error("Invoice or inline Payment changed before workflow refusal")
			}
		})
	}
}

func TestWorkflowLabelsAfterConversionMigration(t *testing.T) {
	binary, env, db := installationFixture(t)
	installMigrationSource(t, db, "044_")
	// 043 has already assigned the Draft role. The blank Invoice definition
	// loses to the preferred Sent label before 044 checks retained names.
	if result, err := db.Exec(context.Background(), `UPDATE statuses SET name=CASE id
		WHEN 11 THEN 'Preliminary' WHEN 20 THEN '   ' END
		WHERE (id=11 AND document_role='draft') OR (id=20 AND name='Invoiced')`); err != nil || result.RowsAffected() != 2 {
		t.Fatalf("prepare renamed Draft and redundant blank label: %v (%d rows)", err, result.RowsAffected())
	}
	env = workflowLabelReviewEnv(t, binary, env, db)
	if out, err := runInstallationCLI(binary, env, "", "-migrate"); err != nil || !bytes.Contains(out, []byte("database migrations applied")) {
		t.Fatalf("valid reviewed source refused: %v: %s", err, out)
	}
	if migrationSnapshot(t, db, `SELECT (EXISTS (SELECT FROM statuses WHERE id=11 AND name='Preliminary' AND category_key='estimate:estimate')
		AND EXISTS (SELECT FROM statuses WHERE id=7 AND category_key='invoice:sent')
		AND NOT EXISTS (SELECT FROM statuses WHERE id=20))::text`) != "true" {
		t.Fatal("expected renamed Estimate Status preserved and redundant Invoice Status consolidated")
	}
}

func workflowLabelReviewEnv(t *testing.T, binary string, env []string, db *pgx.Conn) []string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "review.json")
	if out, err := runInstallationCLI(binary, env, "", "-workflow-preflight", path); err != nil {
		t.Fatalf("workflow inventory: %v: %s", err, out)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var review database.WorkflowPreflight
	if err := json.Unmarshal(data, &review); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(context.Background(), `SELECT jsonb_object_agg(s.id::text,
		CASE w.object_type WHEN 'invoice' THEN 'invoice:sent' WHEN 'estimate' THEN 'estimate:estimate'
		ELSE w.object_type||':pending' END) FROM statuses s JOIN status_workflows w ON w.id=s.workflow_id`).Scan(&review.Mappings); err != nil {
		t.Fatal(err)
	}
	data, err = json.MarshalIndent(review, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return append(env, "FREEFSM_WORKFLOW_MAPPING_FILE="+path)
}

func TestMigrationModesRejectAmbiguousLegacyMapping(t *testing.T) {
	binary, env, db := installationFixture(t)
	installMigrationSource(t, db, "042_")
	if _, err := db.Exec(context.Background(), `INSERT INTO customers(id,display_name) VALUES(10902,'Historical Customer');
		INSERT INTO locations(object_type,object_id,title,is_primary) VALUES
		('customer',10902,'Office',true),('customer',10902,'Other office',true)`); err != nil {
		t.Fatal(err)
	}
	const locations = `SELECT jsonb_agg(to_jsonb(l) ORDER BY id)::text FROM locations l`
	before, ledger := migrationSnapshot(t, db, locations), migrationSnapshot(t, db, migrationLedger)
	for _, args := range [][]string{nil, {"-migrate"}} {
		output, err := runInstallationCLI(binary, append(env, "FREEFSM_ADDR=invalid-address"), "", args...)
		if err == nil || !bytes.Contains(output, []byte("duplicate Primary Locations")) {
			t.Fatalf("args=%v: expected early mapping rejection: %v: %s", args, err, output)
		}
		if migrationSnapshot(t, db, locations) != before || migrationSnapshot(t, db, migrationLedger) != ledger {
			t.Fatal("earlier pending migration ran or source designations were rewritten")
		}
	}
}

func TestMigrationPreflightProtectsLegacyInvoicePayments(t *testing.T) {
	binary, env, db := installationFixture(t)
	// The original release's SQL, including its genuine interior 032 gap.
	// This reconstructs its database, not an original operator backup.
	const source = "9b9a1e6267f581dcaf4d8e398956d88cc7e194c0:internal/database/migrations"
	archive := exec.Command("git", "archive", "--format=zip", source)
	archive.Dir = "../.."
	raw, err := archive.Output()
	if err != nil {
		t.Fatal(err)
	}
	migrations, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := database.RunMigrations(ctx, db.Config().ConnString(), migrations); err != nil {
		t.Fatal(err)
	}
	if migrationSnapshot(t, db, `SELECT count(*)::text FROM schema_migrations`) != "33" {
		t.Fatal("expected exact 33-entry v0.1.0 migration inventory")
	}
	if _, err := db.Exec(ctx, `INSERT INTO items(name,tax_rate) VALUES('Legacy service','municipal rate');
		INSERT INTO companies(id,name,slug) VALUES(10910,'Legacy company','legacy-company');
		INSERT INTO customers(id,company_id,display_name) VALUES(10911,10910,'Legacy customer');
		INSERT INTO invoices(title,customer_id,company_id,line_items,payments,status_id)
		SELECT 'Source invoice',10911,10910,'[{"title":"Work","quantity":1,"unit_price":100}]',
			'[{"id":"recorded-receipt","amount":25,"method":"cash","date":"2020-01-02"}]',s.id
		FROM statuses s JOIN status_workflows w ON s.workflow_id=w.id WHERE w.object_type='invoice' AND s.name='Sent'`); err != nil {
		t.Fatal(err)
	}
	// Supply a reviewed workflow mapping so it cannot mask a late Item
	// rejection. Use the same input on the corrected, successful control.
	sourceDB, err := database.Connect(ctx, db.Config().ConnString())
	if err != nil {
		t.Fatal(err)
	}
	defer sourceDB.Close()
	review, err := sourceDB.WorkflowPreflight(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := db.Query(ctx, `SELECT s.id::text,w.object_type FROM statuses s JOIN status_workflows w ON w.id=s.workflow_id`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id, domain string
		if err := rows.Scan(&id, &domain); err != nil {
			t.Fatal(err)
		}
		review.Mappings[id] = map[string]string{"job": "job:pending", "project": "project:pending", "invoice": "invoice:invoiced", "estimate": "estimate:estimate"}[domain]
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	mapping, err := json.Marshal(review)
	if err != nil {
		t.Fatal(err)
	}
	reviewPath := filepath.Join(t.TempDir(), "workflow.json")
	if err := os.WriteFile(reviewPath, mapping, 0600); err != nil {
		t.Fatal(err)
	}
	env = append(env, "FREEFSM_WORKFLOW_MAPPING_FILE="+reviewPath)
	const payments = `SELECT payments::text FROM invoices WHERE title='Source invoice'`
	original, ledger := migrationSnapshot(t, db, payments), migrationSnapshot(t, db, migrationLedger)
	for _, args := range [][]string{nil, {"-migrate"}} {
		output, err := runInstallationCLI(binary, env, "", args...)
		if err == nil || !bytes.Contains(output, []byte("Item cutover requires explicit resolution")) {
			t.Fatalf("args=%v: expected Item review before 042: %v: %s", args, err, output)
		}
		if migrationSnapshot(t, db, migrationLedger) != ledger || migrationSnapshot(t, db, payments) != original {
			t.Fatal("earlier migration changed legacy payments or ledger")
		}
	}
	if _, err := db.Exec(ctx, `UPDATE items SET tax_rate=' 7.25 % ' WHERE name='Legacy service'`); err != nil {
		t.Fatal(err)
	}
	if output, err := runInstallationCLI(binary, env, "", "-migrate"); err != nil {
		t.Fatalf("corrected Item did not permit the reviewed source upgrade: %v: %s", err, output)
	}
}

func TestMigrationPreflightProtectsEarlierLeaseCheckpoint(t *testing.T) {
	binary, env, db := installationFixture(t)
	installMigrationSource(t, db, "120_")
	adminURL := os.Getenv("FREEFSM_INSTALLATION_TEST_ADMIN_URL")
	if adminURL == "" {
		adminURL = os.Getenv("FREEFSM_TEST_DATABASE_URL")
	}
	adminConfig, err := pgx.ParseConfig(adminURL)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	adminConfig.Database = db.Config().Database
	admin, err := pgx.ConnectConfig(ctx, adminConfig)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx)
	if _, err := admin.Exec(ctx, `ALTER FUNCTION lease_finalized_draft_guard() OWNER TO CURRENT_USER`); err != nil {
		t.Fatal(err)
	}
	ledger := migrationSnapshot(t, db, migrationLedger)
	for _, args := range [][]string{nil, {"-migrate"}} {
		output, err := runInstallationCLI(binary, env, "", args...)
		if err == nil || !bytes.Contains(output, []byte("121_lease_notice_history requires ownership of application routine lease_finalized_draft_guard()")) {
			t.Fatalf("args=%v: expected routine ownership rejection: %v: %s", args, err, output)
		}
		if migrationSnapshot(t, db, migrationLedger) != ledger ||
			migrationSnapshot(t, db, `SELECT (to_regclass('lease_coverage_events') IS NULL)::text`) != "true" {
			t.Fatal("120 committed before the 121 privilege failure")
		}
	}
	if _, err := admin.Exec(ctx, `ALTER FUNCTION lease_finalized_draft_guard() OWNER TO `+pgx.Identifier{db.Config().User}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	if output, err := runInstallationCLI(binary, env, "", "-migrate"); err != nil {
		t.Fatalf("restored ownership did not permit upgrade: %v: %s", err, output)
	}
}

func TestMigrationModesPreserveInstalledFacts(t *testing.T) {
	binary, env, db := pendingMigrationInstallation(t)
	archive := filepath.Join(t.TempDir(), "before.dump")
	if output, err := exec.Command("pg_dump", "--format=custom", "--file", archive, "--dbname", db.Config().ConnString()).CombinedOutput(); err != nil {
		t.Fatalf("capture disposable fixture: %v: %s", err, output)
	}
	before := migrationSnapshot(t, db, migrationFacts)
	installedLedger := migrationSnapshot(t, db, migrationLedger)
	var expectedNames string
	for _, mode := range []string{"explicit", "startup"} {
		t.Run(mode, func(t *testing.T) {
			binary, env, db := binary, env, db
			if mode == "startup" {
				binary, env, db = installationFixture(t)
				if output, err := exec.Command("pg_restore", "--exit-on-error", "--no-owner", "--no-privileges", "--dbname", db.Config().ConnString(), archive).CombinedOutput(); err != nil {
					t.Fatalf("restore identical fixture: %v: %s", err, output)
				}
			}
			if migrationSnapshot(t, db, migrationFacts) != before || migrationSnapshot(t, db, migrationLedger) != installedLedger {
				t.Fatal("mode started from different recorded data")
			}
			source, err := database.Connect(context.Background(), db.Config().ConnString())
			if err != nil {
				t.Fatal(err)
			}
			defer source.Close()
			access := authorization.New(source.Pool)
			checkAccess := func() {
				t.Helper()
				reader, err := access.Principal(context.Background(), authorization.Actor{UserID: 10906})
				if err != nil || reader.RoleID != 10903 || !reader.Allows("customer.view", authorization.All) || reader.Allows("customer.edit", authorization.All) {
					t.Fatalf("recorded reader grants did not produce view-only access: %v", err)
				}
				admin, err := access.Principal(context.Background(), authorization.Actor{UserID: 10905})
				if err != nil || !admin.Protected || !admin.Allows("customer.edit", authorization.All) {
					t.Fatalf("protected Administrator lost access: %v", err)
				}
			}
			checkAccess()
			var ledger string
			for pass := 0; pass < 2; pass++ {
				if mode == "startup" {
					// Cleanup stops this disposable process before the next pass.
					t.Run("serve", func(t *testing.T) { startInstallationHTTP(t, binary, env) })
				} else {
					output, err := runInstallationCLI(binary, append(env, "FREEFSM_ADDR=invalid-address"), "", "-migrate")
					if err != nil || !bytes.Contains(output, []byte("database migrations applied")) {
						t.Fatalf("migration-only: %v: %s", err, output)
					}
					if migrationSnapshot(t, db, `SELECT is_called::text FROM migration_test_worker`) != "false" {
						t.Fatal("migration-only admitted an export worker")
					}
				}
				if migrationSnapshot(t, db, migrationFacts) != before {
					t.Fatal("migration changed recorded identities, grants, history or settings")
				}
				checkAccess()
				if migrationSnapshot(t, db, `SELECT (to_regclass('list_states') IS NOT NULL AND
					(SELECT count(*) FROM schema_migrations WHERE name IN ('125_service_entry_batch_receipts','126_list_state'))=2)::text`) != "true" {
					t.Fatal("migration did not finish both pending steps")
				}
				current := migrationSnapshot(t, db, migrationLedger)
				if pass == 1 && current != ledger {
					t.Fatal("rerun rewrote the migration ledger")
				}
				ledger = current
			}
			names := migrationSnapshot(t, db, `SELECT jsonb_agg(name ORDER BY name)::text FROM schema_migrations`)
			if mode == "explicit" {
				expectedNames = names
			} else if names != expectedNames {
				t.Fatal("explicit and startup modes applied different migration sets")
			}
		})
	}
}

func TestMigrationPreflightAndPartialFailure(t *testing.T) {
	binary, env, db := pendingMigrationInstallation(t)
	ctx := context.Background()
	execSQL := func(query string) {
		t.Helper()
		if _, err := db.Exec(ctx, query); err != nil {
			t.Fatal(err)
		}
	}
	before := migrationSnapshot(t, db, migrationFacts)
	reject := func(message string) {
		t.Helper()
		for _, args := range [][]string{nil, {"-migrate"}} {
			output, err := runInstallationCLI(binary, append(env, "FREEFSM_ADDR=invalid-address"), "", args...)
			if err == nil || !bytes.Contains(output, []byte(message)) || bytes.Contains(output, []byte("listening")) {
				t.Fatalf("args=%v: expected %q: %v: %s", args, message, err, output)
			}
			if migrationSnapshot(t, db, migrationFacts) != before ||
				migrationSnapshot(t, db, `SELECT is_called::text FROM migration_test_worker`) != "false" {
				t.Fatal("denied startup changed installed facts or admitted work")
			}
		}
	}
	execSQL(`INSERT INTO schema_migrations(name) VALUES('999_unknown')`)
	ledger := migrationSnapshot(t, db, migrationLedger)
	reject("unknown to this binary")
	if migrationSnapshot(t, db, migrationLedger) != ledger {
		t.Fatal("unknown ledger changed")
	}
	execSQL(`DELETE FROM schema_migrations WHERE name='999_unknown'`)
	var originalTime time.Time
	if err := db.QueryRow(ctx, `SELECT applied_at FROM schema_migrations WHERE name='004_items'`).Scan(&originalTime); err != nil {
		t.Fatal(err)
	}
	execSQL(`DELETE FROM schema_migrations WHERE name='004_items'`)
	ledger = migrationSnapshot(t, db, migrationLedger)
	reject("unsupported interior migration gap")
	if migrationSnapshot(t, db, migrationLedger) != ledger {
		t.Fatal("unexplained interior gap was replayed")
	}
	if _, err := db.Exec(ctx, `INSERT INTO schema_migrations(name,applied_at) VALUES('004_items',$1)`, originalTime); err != nil {
		t.Fatal(err)
	}
	ledger = migrationSnapshot(t, db, migrationLedger)
	execSQL(`ALTER TABLE schema_migrations DROP CONSTRAINT schema_migrations_pkey`)
	reject("unique migration name")
	if migrationSnapshot(t, db, migrationLedger) != ledger {
		t.Fatal("unsupported schema did not block before migration")
	}
	execSQL(`ALTER TABLE schema_migrations ADD PRIMARY KEY(name)`)
	execSQL(`REVOKE CREATE ON SCHEMA public FROM pg_database_owner, PUBLIC`)
	reject("CREATE privilege")
	if migrationSnapshot(t, db, migrationLedger) != ledger {
		t.Fatal("insufficient privileges did not block before the first pending migration")
	}
	execSQL(`GRANT CREATE ON SCHEMA public TO pg_database_owner`)
	// A real failed ledger write rolls back 126's table creation. The
	// successful earlier 125 checkpoint remains and the source is recoverable.
	execSQL(`ALTER TABLE schema_migrations ADD CHECK(name <> '126_list_state')`)
	reject("record migration 126_list_state")
	if migrationSnapshot(t, db, `SELECT (to_regclass('list_states') IS NULL AND
		EXISTS(SELECT FROM schema_migrations WHERE name='125_service_entry_batch_receipts') AND
		NOT EXISTS(SELECT FROM schema_migrations WHERE name='126_list_state'))::text`) != "true" {
		t.Fatal("failed step was partially applied or earlier checkpoint was lost")
	}
	execSQL(`ALTER TABLE schema_migrations DROP CONSTRAINT schema_migrations_name_check`)
	if output, err := runInstallationCLI(binary, env, "", "-migrate"); err != nil {
		t.Fatalf("retry failed: %v: %s", err, output)
	}
	if migrationSnapshot(t, db, migrationFacts) != before ||
		migrationSnapshot(t, db, `SELECT (to_regclass('list_states') IS NOT NULL)::text`) != "true" {
		t.Fatal("retry failed to recover the installation")
	}
	// Preserve the missing relation under another name so the fault is
	// reversible. A complete ledger, even with a lookalike view, is not proof
	// that 126's durable table survived.
	ledger = migrationSnapshot(t, db, migrationLedger)
	execSQL(`ALTER TABLE list_states RENAME TO retained_list_states`)
	reject("installed 126_list_state requires durable table list_states")
	execSQL(`CREATE VIEW list_states AS SELECT * FROM retained_list_states`)
	reject("installed 126_list_state requires durable table list_states")
	if migrationSnapshot(t, db, migrationLedger) != ledger {
		t.Fatal("preflight changed completed migration history")
	}
	execSQL(`DROP VIEW list_states; ALTER TABLE retained_list_states RENAME TO list_states`)
	execSQL(`ALTER TABLE list_states RENAME revision TO retained_revision`)
	reject("migration ledger for 126_list_state disagrees with list_states.revision")
	execSQL(`ALTER TABLE list_states RENAME retained_revision TO revision`)
	if output, err := runInstallationCLI(binary, env, "", "-migrate"); err != nil {
		t.Fatalf("verified schema still rejected: %v: %s", err, output)
	}
	execSQL(`ALTER TABLE online_save_actions DROP CONSTRAINT online_execution_fence_identity`)
	reject("online_execution_fence_identity")
	execSQL(`ALTER TABLE online_save_actions ADD CONSTRAINT online_execution_fence_identity
		CHECK (NOT execution_fenced OR execution_token IS NOT NULL)`)
	execSQL(`ALTER TABLE restore_email_policy RENAME revision TO retained_revision`)
	reject("restore_email_policy.revision")
	execSQL(`ALTER TABLE restore_email_policy RENAME retained_revision TO revision`)
	execSQL(`ALTER TABLE restore_email_policy_import SET UNLOGGED`)
	reject("requires durable table restore_email_policy_import")
	execSQL(`ALTER TABLE restore_email_policy_import SET LOGGED`)
	// RC1's complete physical schema with its last two ledger rows missing:
	// 125 would replace a constraint and commit before 126 hit list_states.
	execSQL(`INSERT INTO list_states(company_id,user_id,list_key,values_query) VALUES(10901,10906,'jobs','recorded');
		ALTER TABLE operation_admissions DROP COLUMN observed_epoch;
		DROP FUNCTION operation_observation_epoch();
		ALTER TABLE online_save_actions DROP COLUMN execution_review, DROP COLUMN execution_fenced, DROP COLUMN execution_token;
		DROP TABLE restore_email_policy, restore_email_policy_import;
		DELETE FROM schema_migrations WHERE name >= '125_'`)
	// The earlier list_states error would mask a leftover epoch marker.
	if migrationSnapshot(t, db, `SELECT (to_regprocedure('operation_observation_epoch()') IS NULL AND
		NOT EXISTS (SELECT FROM pg_attribute WHERE attrelid='operation_admissions'::regclass
			AND attname='observed_epoch' AND NOT attisdropped))::text`) != "true" {
		t.Fatal("missing-tail fixture still contains migration 128 objects")
	}
	const tailFacts = `SELECT jsonb_build_object(
		'checkpoint125_constraint',(SELECT oid FROM pg_constraint WHERE conrelid='service_entry_operation_receipts'::regclass
			AND conname='service_entry_operation_receipts_code_check'),
		'list_state',(SELECT to_jsonb(s) FROM list_states s WHERE user_id=10906 AND list_key='jobs'))::text`
	ledger, tail := migrationSnapshot(t, db, migrationLedger), migrationSnapshot(t, db, tailFacts)
	reject("unrecorded 126_list_state conflicts with existing list_states")
	if migrationSnapshot(t, db, migrationLedger) != ledger || migrationSnapshot(t, db, tailFacts) != tail {
		t.Fatal("missing tail checkpoints were replayed or installed list state changed")
	}
}

func TestSignalDuringInstalledMigration(t *testing.T) {
	for _, mode := range []string{"explicit", "startup"} {
		t.Run(mode, func(t *testing.T) {
			binary, env, db := pendingMigrationInstallation(t)
			ctx := context.Background()
			before := migrationSnapshot(t, db, migrationFacts)
			// Checkpoint 125 commits normally. Block 126's ledger insertion
			// after its DDL, while both are still in its open transaction.
			if _, err := db.Exec(ctx, `CREATE FUNCTION hold_list_state_checkpoint() RETURNS trigger LANGUAGE plpgsql AS $$
				BEGIN PERFORM pg_advisory_xact_lock(1090126); RETURN NEW; END $$;
				CREATE TRIGGER hold_checkpoint BEFORE INSERT ON schema_migrations FOR EACH ROW
				WHEN (NEW.name='126_list_state') EXECUTE FUNCTION hold_list_state_checkpoint()`); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(ctx, `SELECT pg_advisory_lock(1090126)`); err != nil {
				t.Fatal(err)
			}
			reservation, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			addr := reservation.Addr().String()
			reservation.Close()
			var args []string
			if mode == "explicit" {
				args = []string{"-migrate"}
			}
			childCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
			defer cancel()
			cmd := exec.CommandContext(childCtx, binary, args...)
			cmd.Dir, cmd.Env = filepath.Dir(binary), append(env, "FREEFSM_ADDR="+addr)
			var output bytes.Buffer
			cmd.Stdout, cmd.Stderr = &output, &output
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if cmd.ProcessState == nil {
					cmd.Process.Kill()
					cmd.Wait()
				}
			}()
			const waiting = `SELECT EXISTS(SELECT FROM pg_stat_activity WHERE datname=current_database()
				AND wait_event_type='Lock' AND query LIKE 'INSERT INTO schema_migrations%'
				AND pg_backend_pid()=ANY(pg_blocking_pids(pid)))::text`
			for deadline := time.Now().Add(15 * time.Second); migrationSnapshot(t, db, waiting) != "true"; {
				if time.Now().After(deadline) {
					t.Fatal("process did not reach uncommitted migration checkpoint")
				}
				time.Sleep(20 * time.Millisecond)
			}
			if conn, err := net.DialTimeout("tcp", addr, time.Second); err == nil {
				conn.Close()
				t.Fatal("listener admitted connection during migration")
			}
			start := time.Now()
			if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
				t.Fatal(err)
			}
			err = cmd.Wait()
			want := 0
			if mode == "explicit" {
				want = 1
			}
			if cmd.ProcessState.ExitCode() != want || time.Since(start) >= shutdownBound ||
				!bytes.Contains(output.Bytes(), []byte("phase=migration")) ||
				bytes.Contains(output.Bytes(), []byte("database migrations applied")) || bytes.Contains(output.Bytes(), []byte("msg=listening")) {
				t.Fatalf("interrupted %s: want exit=%d within bound: %v: %s", mode, want, err, output.Bytes())
			}
			if _, err := db.Exec(ctx, `SELECT pg_advisory_unlock(1090126)`); err != nil {
				t.Fatal(err)
			}
			if migrationSnapshot(t, db, `SELECT (to_regclass('list_states') IS NULL AND NOT (SELECT is_called FROM migration_test_worker)
				AND EXISTS(SELECT FROM schema_migrations WHERE name='125_service_entry_batch_receipts')
				AND NOT EXISTS(SELECT FROM schema_migrations WHERE name='126_list_state'))::text`) != "true" ||
				migrationSnapshot(t, db, migrationFacts) != before {
				t.Fatal("interruption admitted a worker or left a partial migration")
			}
			startInstallationHTTP(t, binary, env)
			if migrationSnapshot(t, db, `SELECT (to_regclass('list_states') IS NOT NULL
				AND EXISTS(SELECT FROM schema_migrations WHERE name='126_list_state'))::text`) != "true" ||
				migrationSnapshot(t, db, migrationFacts) != before {
				t.Fatal("restart did not recover the interrupted installation")
			}
		})
	}
}
