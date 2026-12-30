package database

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

func changedAssetReviewEvidence(t *testing.T, key string) string {
	t.Helper()
	data, err := os.ReadFile(os.Getenv(key))
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	// Keep the current snapshot, reviewer and all approval decisions.
	fields["evidence"] = json.RawMessage(`[]`)
	data, err = json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "changed-review.json")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestAssetAssociationResumeAfterIdentityCheckpoint(t *testing.T) {
	dsn := os.Getenv("FREEFSM_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set FREEFSM_TEST_DATABASE_URL")
	}
	db, ctx := tagMigrationDatabaseThrough045(t, dsn, "073_")
	var asset int64
	mustMigrationScan(t, db.Pool.QueryRow(ctx, `WITH customer AS (
		INSERT INTO customers(company_id,display_name) SELECT id,'Checkpoint Customer' FROM companies LIMIT 1
		RETURNING id,company_id
	) INSERT INTO assets(company_id,customer_id,asset_type_id,name)
	SELECT company_id,id,(SELECT min(id) FROM asset_types),'Checkpoint pump' FROM customer RETURNING id`), &asset)
	reviewFixtureAssetIdentities(t, ctx, db, AssetIdentityResolution{ID: asset, Number: "CHECKPOINT", OwnershipClass: "customer_owned"})
	checkpoint := fstest.MapFS{}
	files, err := fs.Glob(MigrationFS(), "073_*.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range files {
		data, err := fs.ReadFile(MigrationFS(), name)
		if err != nil {
			t.Fatal(err)
		}
		checkpoint[name] = &fstest.MapFile{Data: data}
	}
	if err := db.Migrate(ctx, checkpoint); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FREEFSM_ASSET_REVIEW_FILE", "")
	const identityEvidence = `SELECT to_jsonb(i)::text FROM asset_identity_migration_evidence i`
	var before, after string
	mustMigrationScan(t, db.Pool.QueryRow(ctx, identityEvidence), &before)
	// The pending 076 review remains mandatory even though 073 is installed.
	t.Run("missing association", func(t *testing.T) {
		t.Setenv("FREEFSM_ASSET_ASSOCIATION_REVIEW_FILE", "")
		if err := db.Migrate(ctx, MigrationFS()); err == nil || !strings.Contains(err.Error(), "Asset association cutover requires") {
			t.Fatalf("expected association review refusal at checkpoint, got %v", err)
		}
	})
	if err := db.Migrate(ctx, MigrationFS()); err != nil {
		t.Fatal(err)
	}
	mustMigrationScan(t, db.Pool.QueryRow(ctx, identityEvidence), &after)
	if before != after {
		t.Fatal("resuming from 073 rewrote the installed identity evidence")
	}
}

func TestAssetCutoverRequiresIndependentReviewsAndRetainsObservations(t *testing.T) {
	dsn := os.Getenv("FREEFSM_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set FREEFSM_TEST_DATABASE_URL")
	}
	db, ctx := tagMigrationDatabaseThrough045(t, dsn)
	var company, customer, other, site, asset, sameJob, crossJob int64
	mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT id FROM companies ORDER BY id LIMIT 1`), &company)
	mustMigrationScan(t, db.Pool.QueryRow(ctx, `INSERT INTO customers(company_id,display_name) VALUES($1,'Observed site Customer') RETURNING id`, company), &customer)
	mustMigrationScan(t, db.Pool.QueryRow(ctx, `INSERT INTO customers(company_id,display_name) VALUES($1,'Other Job Customer') RETURNING id`, company), &other)
	mustMigrationScan(t, db.Pool.QueryRow(ctx, `INSERT INTO locations(company_id,object_type,object_id,title)
		VALUES($1,'customer',$2,'Pump room') RETURNING id`, company, customer), &site)
	mustMigrationScan(t, db.Pool.QueryRow(ctx, `INSERT INTO assets(customer_id,location_id,asset_type_id,name,serial_number,installed_at)
		VALUES($1,$2,(SELECT min(id) FROM asset_types),'Site pump','P-42','2011-01-01 00:00Z') RETURNING id`, customer, site), &asset)
	const insertJob = `INSERT INTO jobs(company_id,customer_id,asset_id,job_type)
		VALUES($1,$2,$3,'Pump inspection') RETURNING id`
	mustMigrationScan(t, db.Pool.QueryRow(ctx, insertJob, nil, customer, asset), &sameJob)

	// Both inventories include Job references. Keep each old approval so we
	// can pair it with the other review made after the second Job appeared.
	const identity = "FREEFSM_ASSET_REVIEW_FILE"
	const association = "FREEFSM_ASSET_ASSOCIATION_REVIEW_FILE"
	resolution := AssetIdentityResolution{ID: asset, Number: "PUMP-42", OwnershipClass: "company_owned"}
	reviewFixtureAssetIdentities(t, ctx, db, resolution)
	oldIdentity, oldAssociation := os.Getenv(identity), os.Getenv(association)
	mustMigrationScan(t, db.Pool.QueryRow(ctx, insertJob, company, other, asset), &crossJob)
	reviewFixtureAssetIdentities(t, ctx, db, resolution)

	snapshot := func(t *testing.T, query string) string {
		t.Helper()
		var state string
		mustMigrationScan(t, db.Pool.QueryRow(ctx, query), &state)
		return state
	}
	const source = `SELECT jsonb_build_object(
		'migrations',(SELECT jsonb_agg(name ORDER BY name) FROM schema_migrations),
		'assets',(SELECT jsonb_agg(a ORDER BY id) FROM assets a),
		'jobs',(SELECT jsonb_agg(j ORDER BY id) FROM jobs j))::text`
	before := snapshot(t, source)
	for _, tc := range []struct{ name, key, path, want string }{
		{"missing identity", identity, "", "Asset identity review required"},
		{"stale identity", identity, oldIdentity, "Asset identity review is stale"},
		{"changed identity evidence", identity, changedAssetReviewEvidence(t, identity), "Asset identity review is stale"},
		{"missing association", association, "", "Asset association cutover requires"},
		{"stale association", association, oldAssociation, "Asset association review is stale"},
		{"changed association evidence", association, changedAssetReviewEvidence(t, association), "Asset association review is stale"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(tc.key, tc.path)
			if err := db.Migrate(ctx, MigrationFS()); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected %q, got %v", tc.want, err)
			}
			if snapshot(t, source) != before {
				t.Fatal("rejected review changed migration ledger, Assets or Jobs")
			}
		})
	}
	// Even a change to the expected 050/051 result before startup invalidates
	// the reviewed source. Only the migrations themselves may bridge that gap.
	for _, tc := range []struct {
		name, update string
		id           int64
	}{
		{"Asset company drift", `UPDATE assets SET company_id=$1 WHERE id=$2`, asset},
		{"Job company drift", `UPDATE jobs SET company_id=$1 WHERE id=$2`, sameJob},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := db.Pool.Exec(ctx, tc.update, company, tc.id); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if _, err := db.Pool.Exec(ctx, tc.update, nil, tc.id); err != nil {
					t.Fatal(err)
				}
			})
			changed := snapshot(t, source)
			if err := db.Migrate(ctx, MigrationFS()); err == nil || !strings.Contains(err.Error(), "Asset association review is stale") {
				t.Fatalf("expected stale association review, got %v", err)
			}
			if snapshot(t, source) != changed {
				t.Fatal("company drift rejection changed the installed source")
			}
		})
	}
	if err := db.Migrate(ctx, MigrationFS()); err != nil {
		t.Fatal(err)
	}
	var retained bool
	mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT EXISTS (
		SELECT FROM asset_identity_migration_evidence i CROSS JOIN asset_association_migration_evidence r
		WHERE i.evidence->0 @> '{"ownership_class":null,"association_start":null}'::jsonb
		  AND i.resolutions->0 @> '{"ownership_class":"company_owned","number":"PUMP-42"}'::jsonb
		  AND r.evidence->0 @> '{"company_id":null,"effective_date":null,"job_links":[
		    {"company_id":null,"cross_customer":false,"effective_date":null},{"cross_customer":true,"effective_date":null}]}'::jsonb
		  AND (r.evidence #>> '{0,cutover_company_id}')::bigint=$1
		  AND (r.evidence #>> '{0,job_links,0,cutover_company_id}')::bigint=$1
		  AND (r.evidence #>> '{0,job_links,1,company_id}')::bigint=$1
	)`, company), &retained)
	if !retained {
		t.Fatal("review evidence did not distinguish unknown source facts from approved ownership")
	}
	mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT EXISTS (
		SELECT FROM assets a JOIN asset_association_origins o ON o.asset_id=a.id
		JOIN asset_association_periods p ON p.asset_id=a.id
		WHERE a.id=$1 AND a.customer_id=$2 AND a.location_id=$3
		  AND a.number='PUMP-42' AND a.ownership_class='company_owned'
		  AND a.name='Site pump' AND a.serial_number='P-42' AND a.installed_at='2011-01-01 00:00Z'
		  AND o.legacy AND o.customer_id=$2 AND o.location_id=$3
		  AND p.customer_id=$2 AND p.location_id=$3 AND p.event_id=0
		  AND p.starts_on IS NULL AND p.ends_before IS NULL
	) AND (SELECT count(*) FROM asset_association_periods)=1
	  AND NOT EXISTS (SELECT FROM asset_association_events)
	  AND NOT EXISTS (SELECT FROM asset_association_origin_revisions)
	  AND NOT EXISTS (SELECT FROM asset_service_entries)`, asset, customer, site), &retained)
	if !retained {
		t.Fatal("reviewed identity or observed placement changed, or history was inferred")
	}
	mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM job_asset_links)=2 AND count(DISTINCT j.id)=2
		FROM jobs j JOIN job_asset_links l ON l.job_id=j.id
		WHERE j.asset_id=$1 AND l.asset_id=$1 AND l.customer_id=j.customer_id
		  AND l.legacy AND l.linked_on IS NULL AND l.unlinked_at IS NULL
		  AND l.association_event_id=0 AND l.number='PUMP-42'
		  AND ((j.id=$2 AND j.customer_id=$3 AND l.operational AND l.name='Site pump')
		    OR (j.id=$4 AND j.customer_id=$5 AND NOT l.operational
		        AND l.name='Historical Asset (original name unknown)'))`, asset, sameJob, customer, crossJob, other), &retained)
	if !retained {
		t.Fatal("legacy Job links lost their references, unknown dates or Customer boundaries")
	}

	const evidence = `SELECT jsonb_build_object(
		'identity',(SELECT to_jsonb(i) FROM asset_identity_migration_evidence i),
		'association',(SELECT to_jsonb(r) FROM asset_association_migration_evidence r),
		'origins',(SELECT jsonb_agg(o ORDER BY asset_id) FROM asset_association_origins o),
		'links',(SELECT jsonb_agg(l ORDER BY id) FROM job_asset_links l),
		'events',(SELECT count(*) FROM asset_association_events),
		'corrections',(SELECT count(*) FROM asset_association_origin_revisions),
		'service',(SELECT count(*) FROM asset_service_entries))::text`
	records, reviewed := snapshot(t, source), snapshot(t, evidence)
	t.Setenv(identity, "")
	t.Setenv(association, "")
	if err := (&DB{Pool: db.Pool}).Migrate(ctx, MigrationFS()); err != nil {
		t.Fatal(err)
	}
	if snapshot(t, source) != records || snapshot(t, evidence) != reviewed {
		t.Fatal("restart without review files changed migrated records or evidence")
	}
}
