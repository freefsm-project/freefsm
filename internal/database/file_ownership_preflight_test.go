package database

import (
	"context"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

type fileOwnershipQuery func(string) pgx.Row

func (q fileOwnershipQuery) QueryRow(_ context.Context, sql string, _ ...any) pgx.Row {
	return q(sql)
}

type fileOwnershipRow func(...any) error

func (r fileOwnershipRow) Scan(dest ...any) error { return r(dest...) }

func TestFileOwnershipInstalledSchema(t *testing.T) {
	for _, stage := range []string{"before files", "before publication", "publication", "lease collaboration"} {
		t.Run(stage, func(t *testing.T) {
			installed := stage != "before files"
			leases := stage == "lease collaboration"
			publication := stage == "publication" || leases
			checked := false
			q := fileOwnershipQuery(func(sql string) pgx.Row {
				return fileOwnershipRow(func(dest ...any) error {
					switch {
					case strings.Contains(sql, "to_regclass('files')"):
						*dest[0].(*bool) = installed
					case !installed:
						t.Fatal("queried ownership before Files existed")
					case strings.Contains(sql, "108_lease_collaboration"):
						*dest[0].(*bool) = publication
						*dest[1].(*bool) = leases
					default:
						checked = true
						if strings.Contains(sql, "f.removed_by") != publication {
							t.Fatal("remover lookup does not match installed File publication support")
						}
						if strings.Contains(sql, "FROM leases") != leases {
							t.Fatal("Lease parent lookup does not match installed collaboration support")
						}
						return pgx.ErrNoRows
					}
					return nil
				})
			})
			if err := checkFileOwnership(context.Background(), q); err != nil || checked != installed {
				t.Fatalf("ownership checked=%v, err=%v", checked, err)
			}
		})
	}
}

func requireFileOwnershipBlock(t *testing.T, db *DB, reason string) {
	t.Helper()
	ctx := context.Background()
	snapshot := func() string {
		t.Helper()
		var state string
		mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT jsonb_build_array(
			(SELECT jsonb_agg(to_jsonb(m) ORDER BY name) FROM schema_migrations m),
			(SELECT jsonb_agg(to_jsonb(f) ORDER BY id) FROM files f),
			(SELECT jsonb_agg(to_jsonb(i) ORDER BY id) FROM invoices i),
			(SELECT jsonb_agg(to_jsonb(c) ORDER BY id) FROM companies c),
			EXISTS(SELECT FROM pg_attribute WHERE attrelid='invoices'::regclass AND attname='payments' AND NOT attisdropped)
		)::text`), &state)
		return state
	}
	before := snapshot()
	for _, check := range []func() error{
		func() error { return db.CheckMigrationSource(ctx) },
		func() error { return db.Migrate(ctx, settlementMigrationFS(t)) },
		func() error { return db.Migrate(ctx, MigrationFS()) },
	} {
		err := check()
		if err == nil || !strings.Contains(err.Error(), "File ownership preflight: File ") ||
			!strings.Contains(err.Error(), reason) || !strings.Contains(err.Error(), "review") ||
			strings.Contains(err.Error(), "private") {
			t.Fatalf("expected safe File ownership blocker for %s, got %v", reason, err)
		}
		if snapshot() != before {
			t.Fatal("blocked File preflight changed ledger, tenancy, Files or settlement evidence")
		}
	}
}

func TestFileOwnershipBeforeSettlement(t *testing.T) {
	ctx := context.Background()
	db := workflowUpgradeFixture(t, "042_")
	a := seedFileOwnershipTenant(t, ctx, db, "a")
	b := seedFileOwnershipTenant(t, ctx, db, "b")
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := db.Pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO invoices(company_id,customer_id,invoice_number,title) VALUES($1,$2,1,'private')`, a.company, a.customer)
	insertMigrationFile(t, ctx, db, a.company, b.user, "customer", a.customer)
	exec(`UPDATE files SET file_path='private path',original_name='private name'`)
	requireFileOwnershipBlock(t, db, "uploader company")
	exec(`UPDATE files SET uploaded_by=999999`)
	requireFileOwnershipBlock(t, db, "missing uploader")
	exec(`UPDATE files SET uploaded_by=$1,object_id=$2`, a.user, b.customer)
	requireFileOwnershipBlock(t, db, "parent company")
	// A Customer with the same numeric ID cannot satisfy a Job reference.
	exec(`UPDATE files SET object_type='job',object_id=$1`, a.customer)
	requireFileOwnershipBlock(t, db, "parent")
	for _, kind := range []string{"private type", "item", "lease"} {
		exec(`UPDATE files SET object_type=$1`, kind)
		requireFileOwnershipBlock(t, db, "parent")
	}
	// Even an exact parent cannot rescue a multi-company null before 042.
	exec(`UPDATE files SET object_type='customer',company_id=NULL`)
	requireFileOwnershipBlock(t, db, "File company")
	exec(`UPDATE files SET company_id=$1`, a.company)
	if err := db.CheckMigrationSource(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestFileOwnershipLegacyTenancy(t *testing.T) {
	ctx := context.Background()
	db := workflowUpgradeFixture(t, "042_")
	if _, err := db.Pool.Exec(ctx, `INSERT INTO users(id,email,name,password_hash,is_active) VALUES(11,'private@test','private','x',false);
		INSERT INTO customers(id,display_name,deleted_at) VALUES(12,'private',now());
		INSERT INTO files(object_type,object_id,uploaded_by,original_name,stored_name,mime_type,file_size,file_path)
			VALUES('customer',12,11,'private','stored','text/plain',1,'private')`); err != nil {
		t.Fatal(err)
	}
	if err := db.CheckMigrationSource(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `UPDATE files SET company_id=99999; UPDATE users SET company_id=99999;
		UPDATE customers SET company_id=99999`); err != nil {
		t.Fatal(err)
	}
	requireFileOwnershipBlock(t, db, "File company")
	if _, err := db.Pool.Exec(ctx, `INSERT INTO companies(id,name,slug) VALUES(99999,'Recorded','recorded');
		UPDATE files SET company_id=NULL; UPDATE users SET company_id=NULL`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx, settlementMigrationFS(t)); err != nil {
		t.Fatal(err)
	}
	var retained bool
	mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT f.company_id=99999 AND NOT u.is_active AND c.deleted_at IS NOT NULL
		FROM files f JOIN users u ON u.id=f.uploaded_by AND u.company_id=f.company_id
		JOIN customers c ON c.id=f.object_id AND c.company_id=f.company_id`), &retained)
	if !retained {
		t.Fatal("lost archived parent or inactive uploader")
	}
}

func TestFileOwnershipConversionBackfill(t *testing.T) {
	ctx := context.Background()
	db := workflowUpgradeFixture(t, "043_")
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := db.Pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO users(email,name,password_hash) VALUES('private@test','private','x');
		INSERT INTO customers(company_id,display_name) SELECT id,'private' FROM companies;
		INSERT INTO projects(customer_id,name) SELECT id,'private' FROM customers;
		INSERT INTO files(object_type,object_id,uploaded_by,original_name,stored_name,mime_type,file_size,file_path)
			SELECT 'project',p.id,u.id,'private','stored','text/plain',1,'private' FROM projects p CROSS JOIN users u`)
	requireFileOwnershipBlock(t, db, "uploader company")
	exec(`UPDATE users SET company_id=(SELECT id FROM companies)`)
	// Even with a sole company, 043 fills only the File. The Project's
	// Customer cannot supply its ownership until after 047.
	requireFileOwnershipBlock(t, db, "parent company")
	exec(`UPDATE projects SET company_id=(SELECT id FROM companies)`)
	if err := db.CheckMigrationSource(ctx); err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO companies(name,slug) VALUES('Other','other')`)
	if err := db.Migrate(ctx, settlementMigrationFS(t)); err != nil {
		t.Fatal(err)
	}
	var matched bool
	mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT f.company_id=p.company_id FROM files f JOIN projects p ON p.id=f.object_id`), &matched)
	if !matched {
		t.Fatal("043 did not retain typed parent ownership")
	}
}

func TestFileOwnershipHiddenDocuments(t *testing.T) {
	ctx := context.Background()
	db := workflowUpgradeFixture(t, "044_")
	if _, err := db.Pool.Exec(ctx, `INSERT INTO users(company_id,email,name,password_hash) SELECT id,'private@test','private','x' FROM companies;
		INSERT INTO customers(company_id,display_name) SELECT id,'private' FROM companies;
		INSERT INTO estimates(company_id,customer_id,title,conversion_hidden_at) SELECT company_id,id,'private',now() FROM customers;
		INSERT INTO invoices(company_id,customer_id,title,invoice_number,conversion_hidden_at) SELECT company_id,id,'private',1,now() FROM customers;
		INSERT INTO files(company_id,object_type,object_id,uploaded_by,original_name,stored_name,mime_type,file_size,file_path)
			SELECT d.company_id,d.kind,d.id,u.id,'private','stored','text/plain',1,'private'
			FROM (SELECT 'estimate' kind,id,company_id FROM estimates UNION ALL SELECT 'invoice',id,company_id FROM invoices) d
			JOIN users u USING(company_id)`); err != nil {
		t.Fatal(err)
	}
	if err := db.CheckMigrationSource(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestFileOwnershipRecordedRemover(t *testing.T) {
	ctx := context.Background()
	db := workflowUpgradeFixture(t, "999_")
	seedCommentAdministrator(t, db)
	a := seedFileOwnershipTenant(t, ctx, db, "uploader")
	b := seedFileOwnershipTenant(t, ctx, db, "other")
	insertMigrationFile(t, ctx, db, a.company, a.user, "customer", a.customer)
	if err := db.CheckMigrationSource(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `UPDATE files SET removed_at=now(),removed_by=$1`, b.user); err != nil {
		t.Fatal(err)
	}
	requireFileOwnershipBlock(t, db, "remover")
	if _, err := db.Pool.Exec(ctx, `UPDATE files SET removed_by=999999`); err != nil {
		t.Fatal(err)
	}
	requireFileOwnershipBlock(t, db, "remover")
	var remover int64
	mustMigrationScan(t, db.Pool.QueryRow(ctx, `INSERT INTO users(company_id,email,password_hash,name,role,is_active)
		VALUES($1,'private@test','x','private','admin',false) RETURNING id`, a.company), &remover)
	if _, err := db.Pool.Exec(ctx, `UPDATE files SET removed_by=$1`, remover); err != nil {
		t.Fatal(err)
	}
	if err := db.CheckMigrationSource(ctx); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx, MigrationFS()); err != nil {
		t.Fatal(err)
	}
	var retained bool
	mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT uploaded_by=$1 AND removed_by=$2 AND removed_at IS NOT NULL FROM files`, a.user, remover), &retained)
	if !retained {
		t.Fatal("lost distinct uploader or remover evidence")
	}
}

func TestFileOwnershipLease(t *testing.T) {
	ctx := context.Background()
	db := workflowUpgradeFixture(t, "999_")
	seedCommentAdministrator(t, db)
	if _, err := db.Pool.Exec(ctx, `INSERT INTO customers(company_id,display_name) SELECT id,'Owner' FROM companies;
		INSERT INTO leases(company_id,customer_id) SELECT company_id,id FROM customers;
		INSERT INTO lease_master_dependencies(lease_id,company_id,customer_id,lifecycle)
			SELECT id,company_id,customer_id,lifecycle FROM leases;
		INSERT INTO files(company_id,object_type,object_id,uploaded_by,original_name,stored_name,mime_type,file_size,file_path)
			SELECT l.company_id,'lease',l.id,u.id,'private','stored','text/plain',1,'private' FROM leases l JOIN users u USING(company_id)`); err != nil {
		t.Fatal(err)
	}
	if err := db.CheckMigrationSource(ctx); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx, MigrationFS()); err != nil {
		t.Fatal(err)
	}
}
