package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/freefsm-project/freefsm/internal/database"
	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"
)

// Prospective choices for these four fictional people only. No memberships
// or grants are written. In particular, the two legacy admins differ.
var orchardAccounts = []struct {
	name, legacy, proposed    string
	active, forced, completed bool
}{
	{"Aster", "admin", "Administrator", true, false, true},
	{"Birch", "admin", "No permissions", true, false, true},
	{"Cedar", "dispatcher", "No permissions", false, false, false},
	{"Dahlia", "tech", "Technician", true, true, true}, // Empty grants.
}

func TestHistoricalPredecessorUpgrade(t *testing.T) {
	binary, firstEnv, firstDB := installationFixture(t)
	t.Setenv("FREEFSM_INSTALLATION_BINARY", binary)
	for _, variant := range []string{"matching", "primary"} {
		t.Run(variant, func(t *testing.T) {
			env, db := firstEnv, firstDB
			if variant == "primary" {
				_, env, db = installationFixture(t)
			}
			t.Log("PostgreSQL", migrationSnapshot(t, db, "SHOW server_version"))
			checkFacts := orchardPredecessor(t, db, env, variant == "primary")
			ledger := migrationSnapshot(t, db, migrationLedger)
			const installedTables = `SELECT jsonb_agg(tablename ORDER BY tablename)::text
				FROM pg_catalog.pg_tables WHERE schemaname=current_schema()`
			tables := migrationSnapshot(t, db, installedTables)
			ctx := context.Background()
			source, err := database.Connect(ctx, db.Config().ConnString())
			if err != nil {
				t.Fatal(err)
			}
			defer source.Close()
			checkOrchardAccounts(t, source)
			association, err := source.AssetAssociationPreflight(ctx)
			if err != nil {
				t.Fatal(err)
			}
			identity, err := source.AssetIdentityPreflight(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if association.Snapshot == "" || identity.Snapshot == "" || association.Snapshot == identity.Snapshot {
				t.Fatal("expected separate Asset review snapshots")
			}
			refuse := func(reason string) {
				t.Helper()
				out, err := runInstallationCLI(binary, env, "", "-migrate")
				if err == nil || !bytes.Contains(out, []byte(reason)) {
					t.Fatalf("expected %q: %v: %s", reason, err, out)
				}
				checkFacts()
				if migrationSnapshot(t, db, migrationLedger) != ledger {
					t.Fatal("Asset refusal advanced the installed ledger")
				}
				if migrationSnapshot(t, db, installedTables) != tables {
					t.Fatal("Asset refusal changed the installed table inventory")
				}
			}
			refuse("Asset association cutover requires explicit Administrator review")
			association.AdministratorReviewed, association.RetainObservedUnknownDates = true, true
			association.Reviewer, association.Reason = "Aster", "Keep the two Orchard Job links and one placement with unknown dates"
			env = append(env, orchardReviewFile(t, "FREEFSM_ASSET_ASSOCIATION_REVIEW_FILE", association))
			refuse("Asset identity review required")
			identity.Reviewer, identity.Reason = "Aster", "Orchard fixture register assigns these three identities"
			identity.Resolutions = []database.AssetIdentityResolution{
				{ID: 1, Number: "MO-1", OwnershipClass: "customer_owned"},
				{ID: 2, Number: "MO-2", OwnershipClass: "customer_owned"},
				{ID: 3, Number: "MO-3", OwnershipClass: "company_owned"},
			}
			env = append(env, orchardReviewFile(t, "FREEFSM_ASSET_REVIEW_FILE", identity))
			expected, err := fs.Glob(database.MigrationFS(), "*.up.sql")
			if err != nil {
				t.Fatal(err)
			}
			for i, path := range expected {
				expected[i] = strings.TrimSuffix(path, ".up.sql")
			}
			if variant == "primary" {
				stop := slices.Index(expected, "076_job_dispatch")
				if stop < 0 {
					t.Fatal("missing dispatch migration")
				}
				expected = expected[:stop]
			}
			var checkpoint string
			for pass := 1; pass <= 2; pass++ {
				out, err := runInstallationCLI(binary, env, "", "-migrate")
				if variant == "primary" {
					if err == nil || !bytes.Contains(out, []byte("Job dispatch requires Administrator review for Jobs 1:")) {
						t.Fatalf("expected only Job 1 to require review: %v: %s", err, out)
					}
					orchardAssert(t, db, "dispatch rollback", `to_regclass('job_dispatch_legacy_inventory') IS NULL
						AND to_regclass('job_dispatch_legacy_approvals') IS NULL`)
				} else {
					if err != nil || !bytes.Contains(out, []byte("database migrations applied")) {
						t.Fatalf("matching assignment migration: %v: %s", err, out)
					}
					// The CLI and verifier can render the same timestamptz in different
					// zones. Decode the evidence using the original assignment types.
					orchardAssert(t, db, "dispatch evidence", `NOT EXISTS (SELECT FROM job_dispatch_legacy_approvals)
						AND (SELECT count(*)=27 FROM job_dispatch_legacy_inventory i JOIN jobs j ON j.id=i.job_id
						WHERE cardinality(i.reasons)=0 AND i.source->'job'->'assignments'=j.assignments
						AND ARRAY(SELECT a FROM jsonb_populate_recordset(NULL::job_assignments,i.source->'assignments') a)
						  = ARRAY(SELECT a FROM job_assignments a WHERE a.job_id=j.id ORDER BY a.id))`)
				}
				checkFacts()
				checkOrchardReviews(t, db, ledger, identity, association)
				var names []string
				if err := db.QueryRow(ctx, `SELECT array_agg(name ORDER BY name COLLATE "C") FROM schema_migrations`).Scan(&names); err != nil || !slices.Equal(names, expected) {
					t.Fatalf("unexpected migration checkpoint on pass %d: %v", pass, err)
				}
				current := migrationSnapshot(t, db, migrationLedger)
				if pass == 2 && current != checkpoint {
					t.Fatal("retry changed checkpoint")
				}
				checkpoint = current
			}
		})
	}
}

func orchardPredecessor(t *testing.T, db *pgx.Conn, env []string, primary bool) func() {
	t.Helper()
	ctx := context.Background()
	const v057 = "295598ff9c88a9db1d35fd7fc57d153c6c5f873a"
	const initializer = "testdata/historical_initializer.go"
	runHistoricalDriver(t, db, v057, initializer)
	hash, err := bcrypt.GenerateFromPassword([]byte(reviewPassword), bcrypt.DefaultCost)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range orchardAccounts {
		if _, err := db.Exec(ctx, `INSERT INTO users(company_id,name,email,password_hash,role,is_active,force_password_change,onboarding_completed_at)
			SELECT id,$1::text,$1::text||'@orchard.example.test',$2,$3,$4,$5,CASE WHEN $6 THEN now() END FROM companies`,
			a.name, string(hash), a.legacy, a.active, a.forced, a.completed); err != nil {
			t.Fatal(err)
		}
	}
	seed, err := os.ReadFile("testdata/v057_predecessor.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, string(seed)); err != nil {
		t.Fatal(err)
	}
	if primary {
		if _, err := db.Exec(ctx, `UPDATE job_assignments SET role='primary' WHERE job_id=1 AND user_id=4`); err != nil {
			t.Fatal(err)
		}
	}
	files := map[string]string{}
	for i := 1; i <= 2; i++ {
		name := fmt.Sprintf("orchard-%d.txt", i)
		body := fmt.Sprintf("Fictional orchard inspection %d\n", i)
		path := writeInstallationFile(t, env, name, []byte(body))
		files[path] = body
		if _, err := db.Exec(ctx, `INSERT INTO files(company_id,object_type,object_id,original_name,stored_name,mime_type,file_size,file_path,uploaded_by)
			SELECT company_id,'invoice',id,$1,$1,'text/plain',$2,$3,2 FROM invoices WHERE job_id=$4`, name, len(body), path, i); err != nil {
			t.Fatal(err)
		}
	}
	orchardAssert(t, db, "predecessor", orchardProfile+` AND (SELECT count(*)=53 FROM schema_migrations)`)
	old := migrationSnapshot(t, db, migrationLedger)
	check := historicalFacts(t, db, map[string]string{
		"invoices": `SELECT jsonb_agg((to_jsonb(i)-'tax_rate') || jsonb_build_object('tax_rate',i.tax_rate::text) ORDER BY i.id)::text
			FROM (SELECT id,company_id,customer_id,job_id,estimate_id,status_id,invoice_number,title,notes,settlement_state,
			invoice_date,due_date,tax_rate,line_items,display_settings,custom_fields,created_at,updated_at,deleted_at,conversion_hidden_at FROM invoices) i`,
	}, "users", "customers", "customer_contacts", "locations", "assets", "jobs", "job_assignments", "time_entries",
		"items", "files", "status_workflows", "statuses")
	checkFacts := func() {
		t.Helper()
		check(t, db)
		for path, body := range files {
			if data, err := os.ReadFile(path); err != nil || string(data) != body {
				t.Fatal("inherited Invoice File missing or changed")
			}
		}
	}
	runHistoricalDriver(t, db, historicalV070, initializer)
	checkFacts()
	var inherited bool
	if err := db.QueryRow(ctx, `SELECT count(*)=55 AND jsonb_agg(m) @> $1::jsonb
		AND count(*) FILTER (WHERE name IN ('042_normalized_invoice_settlement','044_category_status_workflows',
		'052_mobile_sessions','053_active_time_entry_invariant'))=4 FROM schema_migrations m`, old).Scan(&inherited); err != nil || !inherited {
		t.Fatalf("v0.7.0 did not inherit the predecessor ledger: %v", err)
	}
	return checkFacts
}

func orchardAssert(t *testing.T, db *pgx.Conn, stage, predicate string) {
	t.Helper()
	if migrationSnapshot(t, db, "SELECT ("+predicate+")::text") != "true" {
		t.Fatalf("unexpected Orchard %s", stage)
	}
}

const orchardProfile = `(SELECT count(*)=1 FROM companies)
 AND (SELECT count(*)=4 AND count(onboarding_completed_at)=3
 AND bool_and((onboarding_completed_at IS NULL)=(id=3) AND force_password_change=(id=4)) FROM users)
 AND (SELECT count(*)=15 AND count(deleted_at)=1 FROM customers)
 AND (SELECT count(*)=7 FROM customer_contacts) AND (SELECT count(*)=22 FROM locations)
 AND (SELECT count(*)=27 AND count(asset_id)=2 AND count(DISTINCT asset_id)=2
 AND bool_and(jsonb_array_length(assignments)>0 AND subtasks='[]') FROM jobs)
 AND (SELECT count(*)=30 FROM job_assignments)
 AND (SELECT count(*)=3 AND count(location_id)=1 FROM assets)
 AND (SELECT count(*)=1 FROM time_entries) AND (SELECT count(*)=5 FROM items)
 AND (SELECT count(*)=2 AND count(DISTINCT job_id)=2 AND sum(jsonb_array_length(line_items))=7
 AND bool_and(settlement_state='unpaid') FROM invoices)
 AND (SELECT count(*)=2 AND count(DISTINCT object_id)=2 AND bool_and(object_type='invoice') FROM files)
 AND (SELECT count(*)=4 FROM status_workflows)
 AND (SELECT count(*)=26 AND count(*) FILTER (WHERE category_key='job:pending')=3
 AND count(*) FILTER (WHERE category_key='project:in_progress')=2 FROM statuses)
 AND NOT EXISTS (SELECT FROM projects) AND NOT EXISTS (SELECT FROM estimates) AND NOT EXISTS (SELECT FROM comments)
 AND NOT EXISTS (SELECT FROM invoice_payments) AND NOT EXISTS (SELECT FROM payment_invoice_allocations)
 AND NOT EXISTS (SELECT FROM document_deliveries) AND NOT EXISTS (SELECT FROM document_delivery_events)
 AND NOT EXISTS (SELECT FROM estimate_invoice_conversion_cycles) AND NOT EXISTS (SELECT FROM estimate_invoice_conversion_operations)`

func checkOrchardAccounts(t *testing.T, db *database.DB) {
	t.Helper()
	inventory, err := db.AuthorizationPreflight(context.Background())
	// v0.7.0 predates 054, so even the ledger needs review.
	if err != nil || !inventory.ReviewRequired || inventory.RecordedGrantStorage != "unknown" ||
		len(inventory.Users) != len(orchardAccounts) || len(inventory.Migrations) != 55 {
		t.Fatalf("unexpected legacy authorization inventory: %v", err)
	}
	for i, a := range orchardAccounts {
		u := inventory.Users[i]
		if u.ID != int64(i+1) || u.Name != a.name || u.LegacyRole != a.legacy || u.Enabled != a.active || a.proposed == "" {
			t.Fatalf("unmatched prospective decision for Orchard account %d", i+1)
		}
	}
}

func orchardReviewFile(t *testing.T, key string, review any) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "review.json")
	data, err := json.Marshal(review)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return key + "=" + path
}

func checkOrchardReviews(t *testing.T, db *pgx.Conn, ledger string, identity database.AssetIdentityReview, association database.AssetAssociationReview) {
	t.Helper()
	// Frozen legacy approvers can review authorization. Neither qualifies for
	// 076_job_dispatch until a protected membership is actually activated.
	orchardAssert(t, db, "pending authorization", ` (SELECT NOT ready AND NOT fresh_install FROM authorization_state)
		AND (SELECT array_agg(user_id ORDER BY user_id)=ARRAY[1,2]::bigint[] FROM authorization_legacy_approvers)
		AND NOT EXISTS (SELECT FROM users WHERE authorization_role_id IS NOT NULL)
		AND NOT EXISTS (SELECT FROM authorization_reviews)
		AND NOT EXISTS (SELECT FROM authorization_grants g JOIN authorization_roles r ON g.role_id=r.id WHERE NOT r.protected)`)
	for _, a := range orchardAccounts {
		var protected bool
		var grants, permissions int
		err := db.QueryRow(context.Background(), `SELECT r.protected,
			(SELECT count(*) FROM authorization_grants WHERE role_id=r.id),
			(SELECT count(DISTINCT permission) FROM authorization_permissions)
			FROM authorization_roles r WHERE r.name=$1`, a.proposed).Scan(&protected, &grants, &permissions)
		wantProtected := a.proposed == "Administrator"
		wantGrants := 0
		if wantProtected {
			wantGrants = permissions
		}
		if err != nil || permissions == 0 || protected != wantProtected || grants != wantGrants {
			t.Fatalf("unexpected proposed Role %q for %s: protected=%v grants=%d, want protected=%v grants=%d: %v",
				a.proposed, a.name, protected, grants, wantProtected, wantGrants, err)
		}
	}
	orchardAssert(t, db, "retained facts", orchardProfile+`
		AND (SELECT count(*)=2 FROM job_asset_links l JOIN jobs j ON j.id=l.job_id AND j.asset_id=l.asset_id
			WHERE l.legacy AND l.operational AND l.linked_on IS NULL AND j.customer_id=l.customer_id)
		AND (SELECT count(*)=3 FROM asset_association_origins o JOIN assets a ON a.id=o.asset_id
			WHERE o.legacy AND a.customer_id=o.customer_id AND a.location_id IS NOT DISTINCT FROM o.location_id
			AND a.number='MO-'||a.id AND a.ownership_class=CASE WHEN a.id=3 THEN 'company_owned' ELSE 'customer_owned' END)`)
	var ok bool
	err := db.QueryRow(context.Background(), `SELECT (SELECT jsonb_agg(m) @> $1::jsonb FROM schema_migrations m)
		AND (SELECT snapshot=$2 AND evidence=$3 AND resolutions=$4 FROM asset_identity_migration_evidence)
		AND (SELECT snapshot=$5 AND evidence=$6 FROM asset_association_migration_evidence)`,
		ledger, identity.Snapshot, identity.Evidence, identity.Resolutions, association.Snapshot, association.Evidence).Scan(&ok)
	if err != nil || !ok {
		t.Fatalf("changed inherited ledger or Asset evidence: %v", err)
	}
}
