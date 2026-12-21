package database

import (
	"context"
	"encoding/json"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"
)

func checkCommentSourceReadOnly(t *testing.T, db *DB) {
	t.Helper()
	ctx := context.Background()
	config := db.Pool.Config()
	config.ConnConfig.RuntimeParams["default_transaction_read_only"] = "on"
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	reader := &DB{Pool: pool}
	if err := reader.CheckCompatibility(ctx); err != nil {
		t.Fatal(err)
	}
	if err := reader.CheckMigrationSource(ctx); err != nil {
		t.Fatal(err)
	}
}

func requireCommentBlock(t *testing.T, db *DB, reason string) {
	t.Helper()
	ctx := context.Background()
	before := historyLedger(t, db)
	snapshot := func() string {
		var data string
		mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT jsonb_agg(to_jsonb(c) ORDER BY id)::text FROM comments c`), &data)
		return data
	}
	facts := snapshot()
	for _, check := range []func() error{
		func() error { return db.CheckMigrationSource(ctx) },
		func() error { return db.Migrate(ctx, MigrationFS()) },
	} {
		err := check()
		if err == nil || !strings.Contains(err.Error(), "Comment ownership preflight") ||
			!strings.Contains(err.Error(), reason) || !strings.Contains(err.Error(), "review") ||
			strings.Contains(err.Error(), "private") {
			t.Fatalf("expected safe, actionable %s blocker, got %v", reason, err)
		}
		if !slices.Equal(before, historyLedger(t, db)) || facts != snapshot() {
			t.Fatal("blocked preflight changed migration ledger or Comment evidence")
		}
	}
}

func TestCommentOwnershipOriginalSource(t *testing.T) {
	ctx := context.Background()
	db := workflowUpgradeFixture(t, "000_")
	const original = "badcb0da45e79a14e08161e5b90ef3907f1fed51"
	source := exactHistorySQL(t, original)
	// Original 009 sets the shared sequence from an existing document ID.
	first := maps.Clone(source)
	maps.DeleteFunc(first, func(name string, _ *fstest.MapFile) bool { return name >= "009_" })
	if err := db.Migrate(ctx, first); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO customers(id,display_name) VALUES(51,'private customer');
		INSERT INTO estimates(customer_id,title) VALUES(51,'Recorded')`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx, source); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO comments(object_type,object_id,author_id,content) VALUES('customer',51,52,'private text')`); err != nil {
		t.Fatal(err)
	}
	requireCommentBlock(t, db, "author")
	if _, err := db.Pool.Exec(ctx, `INSERT INTO users(id,name,email,password_hash,is_active)
		VALUES(52,'private author','private@test','x',false);
		INSERT INTO comments(object_type,object_id,author_id,content) VALUES('job',51,52,'private text')`); err != nil {
		t.Fatal(err)
	}
	// Same numeric ID as an existing Customer is not evidence of a Job.
	requireCommentBlock(t, db, "parent")
	if _, err := db.Pool.Exec(ctx, `INSERT INTO jobs(id,customer_id,job_type) VALUES(51,51,'Recorded Job')`); err != nil {
		t.Fatal(err)
	}
	checkCommentSourceReadOnly(t, db)
	review, err := db.WorkflowPreflight(ctx)
	if err != nil {
		t.Fatal(err)
	}
	mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT jsonb_object_agg(s.id::text,
		CASE w.object_type WHEN 'invoice' THEN 'invoice:invoiced'
		WHEN 'estimate' THEN 'estimate:estimate' ELSE w.object_type||':pending' END)
		FROM statuses s JOIN status_workflows w ON w.id=s.workflow_id`), &review.Mappings)
	raw, err := json.Marshal(review)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "review.json")
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FREEFSM_WORKFLOW_MAPPING_FILE", path)
	if err := db.Migrate(ctx, MigrationFS()); err != nil {
		t.Fatal(err)
	}
	var retained int
	mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT count(*) FROM comments c JOIN users u ON u.id=c.author_id
		WHERE c.author_id=52 AND NOT u.is_active AND c.company_id=u.company_id AND c.object_id=51
		AND c.content='private text' AND c.reply_to IS NULL AND c.removed_at IS NULL`), &retained)
	if retained != 2 {
		t.Fatal("lost original author or invented history")
	}
}

func seedCommentAdministrator(t *testing.T, db *DB) {
	t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte("fixture"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(context.Background(), `INSERT INTO users(company_id,email,password_hash,name,role)
		SELECT id,'protected@test',$1,'Administrator','admin' FROM companies LIMIT 1`, string(hash)); err != nil {
		t.Fatal(err)
	}
}

func TestCommentOwnershipCompanyBoundaries(t *testing.T) {
	ctx := context.Background()
	for _, cutoff := range []string{"042_", "043_", "999_"} {
		t.Run(cutoff, func(t *testing.T) {
			db := workflowUpgradeFixture(t, cutoff)
			if cutoff == "999_" {
				seedCommentAdministrator(t, db)
			}
			a := seedFileOwnershipTenant(t, ctx, db, "A")
			b := seedFileOwnershipTenant(t, ctx, db, "B")
			exec := func(sql string, args ...any) {
				t.Helper()
				if _, err := db.Pool.Exec(ctx, sql, args...); err != nil {
					t.Fatal(err)
				}
			}
			exec(`UPDATE customers SET deleted_at=now() WHERE id=$1`, a.customer)
			exec(`INSERT INTO comments(company_id,object_type,object_id,author_id,content)
				VALUES($1,'customer',$2,$3,'private text')`, a.company, a.customer, b.user)
			requireCommentBlock(t, db, "company")
			exec(`UPDATE comments SET author_id=$1,object_id=$2`, a.user, b.customer)
			requireCommentBlock(t, db, "company")
			exec(`UPDATE comments SET object_id=$1,company_id=$2`, a.customer, b.company)
			requireCommentBlock(t, db, "company")
			exec(`UPDATE comments SET company_id=$1,object_type='private target'`, a.company)
			requireCommentBlock(t, db, "parent")
			exec(`UPDATE comments SET object_type='customer'`)
			if cutoff == "043_" {
				// 043 can recover a missing relation company from its exact parent.
				exec(`UPDATE comments SET company_id=NULL`)
			}
			if err := db.CheckMigrationSource(ctx); err != nil {
				t.Fatal(err)
			}
			exec(`UPDATE users SET company_id=NULL WHERE id=$1`, a.user)
			requireCommentBlock(t, db, "company")
			exec(`UPDATE users SET company_id=$1 WHERE id=$2`, a.company, a.user)
			exec(`UPDATE customers SET company_id=NULL WHERE id=$1`, a.customer)
			requireCommentBlock(t, db, "company")
			exec(`UPDATE customers SET company_id=$1 WHERE id=$2`, a.company, a.customer)
			if cutoff == "999_" {
				exec(`UPDATE comments SET removed_at=now(),removed_by=$1`, b.user)
				requireCommentBlock(t, db, "remover")
				exec(`UPDATE comments SET removed_by=NULL`)
				checkCommentSourceReadOnly(t, db)
				if err := db.Migrate(ctx, MigrationFS()); err != nil {
					t.Fatal(err)
				}
				var unknown bool
				mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT removed_at IS NOT NULL AND removed_by IS NULL FROM comments`), &unknown)
				if !unknown {
					t.Fatal("lost removal or fabricated a remover")
				}
				exec(`INSERT INTO comments(company_id,object_type,object_id,author_id,content,reply_to)
					SELECT $1,'customer',$2,$3,'private reply',id FROM comments`, b.company, b.customer, b.user)
				requireCommentBlock(t, db, "reply parent")
				exec(`UPDATE comments SET author_id=999999`)
				requireCommentBlock(t, db, "author")
			}
		})
	}
}

func TestCommentOwnershipRetainedDocumentParents(t *testing.T) {
	ctx := context.Background()
	db := taggedConversionSource(t)
	if _, err := db.Pool.Exec(ctx, `INSERT INTO comments(company_id,object_type,object_id,author_id,content)
		SELECT e.company_id,'estimate',e.id,u.id,'private estimate' FROM estimates e JOIN users u USING(company_id)
		UNION ALL SELECT i.company_id,'invoice',i.id,u.id,'private invoice' FROM invoices i JOIN users u USING(company_id)`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := db.CheckMigrationSource(ctx); err != nil {
			t.Fatal(err)
		}
		if err := db.Migrate(ctx, MigrationFS()); err != nil {
			t.Fatal(err)
		}
		var retained bool
		mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT count(*)=4 AND bool_and(c.author_id=u.id AND c.reply_to IS NULL AND c.removed_by IS NULL)
			AND count(e.deleted_at)=1 AND count(e.conversion_hidden_at)=1 AND count(i.conversion_hidden_at)=1
			FROM comments c JOIN users u USING(company_id)
			LEFT JOIN estimates e ON c.object_type='estimate' AND c.object_id=e.id
			LEFT JOIN invoices i ON c.object_type='invoice' AND c.object_id=i.id`), &retained)
		if !retained {
			t.Fatal("archived or converted Comment history lost")
		}
	}
}

func TestCommentOwnershipLegacyTenancy(t *testing.T) {
	ctx := context.Background()
	db := workflowUpgradeFixture(t, "042_")
	if _, err := db.Pool.Exec(ctx, `INSERT INTO users(id,email,name,password_hash) VALUES(11,'private@test','private','x');
		INSERT INTO customers(id,display_name) VALUES(12,'private');
		INSERT INTO comments(object_type,object_id,author_id,content) VALUES('customer',12,11,'private text')`); err != nil {
		t.Fatal(err)
	}
	if err := db.CheckMigrationSource(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `UPDATE users SET company_id=99999; UPDATE customers SET company_id=99999;
		UPDATE comments SET company_id=99999`); err != nil {
		t.Fatal(err)
	}
	requireCommentBlock(t, db, "company")
}

func TestCommentOwnership043CannotBorrowLaterBackfills(t *testing.T) {
	ctx := context.Background()
	for _, kind := range []string{"project", "asset", "estimate", "invoice"} {
		t.Run(kind, func(t *testing.T) {
			db := workflowUpgradeFixture(t, "043_")
			exec := func(sql string) {
				t.Helper()
				if _, err := db.Pool.Exec(ctx, sql); err != nil {
					t.Fatal(err)
				}
			}
			exec(`INSERT INTO users(company_id,email,name,password_hash) SELECT id,'private@test','private','x' FROM companies;
				INSERT INTO customers(company_id,display_name) SELECT id,'private' FROM companies`)
			switch kind {
			case "project":
				exec(`INSERT INTO projects(customer_id,name) SELECT id,'private' FROM customers`)
			case "asset":
				exec(`INSERT INTO assets(customer_id,name,asset_type_id) SELECT id,'private',(SELECT min(id) FROM asset_types) FROM customers`)
			case "estimate":
				exec(`INSERT INTO estimates(customer_id,title) SELECT id,'private' FROM customers`)
			case "invoice":
				exec(`INSERT INTO invoices(customer_id,title,invoice_number) SELECT id,'private',1 FROM customers`)
			}
			if kind == "project" || kind == "asset" {
				exec(`INSERT INTO companies(name,slug) VALUES('Other','other')`)
			}
			if _, err := db.Pool.Exec(ctx, `INSERT INTO comments(object_type,object_id,author_id,content)
				SELECT $1,p.id,u.id,'private text' FROM `+kind+`s p CROSS JOIN users u`, kind); err != nil {
				t.Fatal(err)
			}
			requireCommentBlock(t, db, "company")
			if kind == "project" || kind == "asset" {
				// Explicit relation ownership survives 043 and 050 can then
				// backfill the child from its Customer.
				exec(`UPDATE comments SET company_id=(SELECT company_id FROM users)`)
			} else {
				exec(`UPDATE ` + kind + `s SET company_id=(SELECT company_id FROM users)`)
			}
			if err := db.CheckMigrationSource(ctx); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestCommentOwnershipCutoverRace(t *testing.T) {
	for _, cutoff := range []string{"042_", "043_", "058_"} {
		t.Run(cutoff, func(t *testing.T) {
			db := workflowUpgradeFixture(t, cutoff)
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			before := historyLedger(t, db)
			if _, err := db.Pool.Exec(ctx, `INSERT INTO customers(display_name,company_id)
				VALUES('private',(SELECT min(id) FROM companies))`); err != nil {
				t.Fatal(err)
			}
			writer, err := db.Pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer writer.Rollback(context.Background())
			// Invisible to the initial inventory. RowExclusive on Comments
			// must delay cutover until the original author can be rechecked.
			if _, err := writer.Exec(ctx, `INSERT INTO comments(company_id,object_type,object_id,author_id,content)
				SELECT CASE WHEN $1 THEN company_id END,'customer',id,999999,'private text' FROM customers`, cutoff == "058_"); err != nil {
				t.Fatal(err)
			}
			source := settlementMigrationFS(t)
			if cutoff == "058_" {
				const name = "058_comment_threads.up.sql"
				data, err := fs.ReadFile(MigrationFS(), name)
				if err != nil {
					t.Fatal(err)
				}
				source = fstest.MapFS{name: &fstest.MapFile{Data: data}}
			}
			done := make(chan error, 1)
			go func() { done <- db.Migrate(ctx, source) }()
			for {
				var waiting bool
				if err := writer.QueryRow(ctx, `SELECT EXISTS(SELECT FROM pg_locks
					WHERE relation='comments'::regclass AND NOT granted AND pg_backend_pid()=ANY(pg_blocking_pids(pid)))`).Scan(&waiting); err != nil {
					t.Fatal(err)
				}
				if waiting {
					break
				}
				select {
				case err := <-done:
					t.Fatalf("cutover did not wait for Comment writer: %v", err)
				case <-time.After(10 * time.Millisecond):
				}
			}
			if err := writer.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			if err := <-done; err == nil || !strings.Contains(err.Error(), "missing author") {
				t.Fatalf("cutover failed to reject late invalid author: %v", err)
			}
			if !slices.Equal(before, historyLedger(t, db)) {
				t.Fatal("migration ledger advanced despite late invalid author")
			}
			var unchanged bool
			mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT author_id=999999 AND company_id IS NOT DISTINCT FROM
				(CASE WHEN $1 THEN (SELECT min(id) FROM companies) END) FROM comments`, cutoff == "058_"), &unchanged)
			if !unchanged {
				t.Fatal("ownership transition committed before validation")
			}
			if cutoff == "058_" {
				requireCommentBlock(t, db, "author")
			}
		})
	}
}

func TestCommentOwnershipNativeAssetAndLease(t *testing.T) {
	ctx := context.Background()
	db := workflowUpgradeFixture(t, "999_")
	seedCommentAdministrator(t, db)
	if _, err := db.Pool.Exec(ctx, `INSERT INTO customers(company_id,display_name) SELECT id,'Owner' FROM companies;
		INSERT INTO assets(company_id,asset_type_id,name,ownership_class)
			SELECT id,(SELECT min(id) FROM asset_types),'Pump','company_owned' FROM companies;
		INSERT INTO leases(company_id,customer_id) SELECT company_id,id FROM customers;
		INSERT INTO lease_master_dependencies(lease_id,company_id,customer_id,lifecycle)
			SELECT id,company_id,customer_id,lifecycle FROM leases;
		INSERT INTO comments(company_id,object_type,object_id,author_id,content)
			SELECT a.company_id,'asset',a.id,u.id,'private asset' FROM assets a JOIN users u USING(company_id)
			UNION ALL SELECT l.company_id,'lease',l.id,u.id,'private lease' FROM leases l JOIN users u USING(company_id);
		INSERT INTO comments(company_id,object_type,object_id,author_id,content,reply_to)
			SELECT company_id,object_type,object_id,author_id,'private reply',id FROM comments;
		UPDATE comments SET removed_at=now(),removed_by=author_id WHERE reply_to IS NULL`); err != nil {
		t.Fatal(err)
	}
	if err := db.CheckMigrationSource(ctx); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx, MigrationFS()); err != nil {
		t.Fatal(err)
	}
	var replies int
	mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT count(*) FROM comments c JOIN comments root ON root.id=c.reply_to
		WHERE root.removed_at IS NOT NULL AND c.content='private reply'`), &replies)
	if replies != 2 {
		t.Fatal("expected both replies retained under removed roots")
	}
}
