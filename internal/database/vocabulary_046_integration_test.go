package database

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestVocabulary046PreservesOrphanLinks(t *testing.T) {
	dsn := os.Getenv("FREEFSM_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set FREEFSM_TEST_DATABASE_URL")
	}
	for _, tc := range []struct {
		name string
		late bool
	}{
		{"046 only", false},
		{"writer commits after initial inventory", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, parent := tagMigrationDatabaseThrough045(t, dsn)
			ctx, cancel := context.WithTimeout(parent, 15*time.Second)
			defer cancel()
			const name = "046_tag_ownership.up.sql"
			data, err := fs.ReadFile(MigrationFS(), name)
			if err != nil {
				t.Fatal(err)
			}
			var source fs.FS = fstest.MapFS{name: &fstest.MapFile{Data: data}}
			var company, tag, link int64
			mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT id FROM companies`), &company)
			mustMigrationScan(t, db.Pool.QueryRow(ctx, `INSERT INTO tags(name) VALUES('private label') RETURNING id`), &tag)
			writer, err := db.Pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer writer.Rollback(parent)
			mustMigrationScan(t, writer.QueryRow(ctx, `INSERT INTO tag_links(company_id,tag_id,object_type,object_id)
				VALUES($1,$2,'customer',999999) RETURNING id`, company, tag), &link)
			migrator := db
			if tc.late {
				source = MigrationFS()
				config := db.Pool.Config()
				config.ConnConfig.RuntimeParams["default_transaction_isolation"] = "repeatable read"
				pool, err := pgxpool.NewWithConfig(ctx, config)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(pool.Close)
				migrator = &DB{Pool: pool}
				var isolation string
				mustMigrationScan(t, pool.QueryRow(ctx, `SHOW transaction_isolation`), &isolation)
				if isolation != "repeatable read" {
					t.Fatalf("migration connection isolation = %q, want repeatable read", isolation)
				}
			} else if err := writer.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- migrator.Migrate(ctx, source) }()
			if tc.late {
				// The uncommitted link is invisible to 059's initial inventory.
				// Its FK can block the lock on tags before we reach tag_links.
				for {
					var waiting bool
					mustMigrationScan(t, writer.QueryRow(ctx, `SELECT EXISTS(SELECT FROM pg_locks
						WHERE relation IN ('tags'::regclass,'tag_links'::regclass)
						AND mode='AccessExclusiveLock' AND NOT granted
						AND pg_backend_pid()=ANY(pg_blocking_pids(pid)))`), &waiting)
					if waiting {
						break
					}
					select {
					case err := <-done:
						t.Fatalf("046 did not wait for link writer: %v", err)
					case <-time.After(10 * time.Millisecond):
					}
				}
				if err := writer.Commit(ctx); err != nil {
					t.Fatal(err)
				}
			}
			err = <-done
			want := fmt.Sprintf("046_tag_ownership vocabulary preflight: requires explicit review: unmapped legacy tag link %d", link)
			if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "private label") {
				t.Fatalf("expected link ID for review, got %v", err)
			}
			var preserved, applied bool
			mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT EXISTS(
				SELECT FROM tag_links l JOIN tags t ON t.id=l.tag_id
				WHERE l.id=$1 AND l.tag_id=$2 AND l.company_id=$3 AND l.object_type='customer'
				AND l.object_id=999999 AND t.company_id IS NULL),
				EXISTS(SELECT FROM schema_migrations WHERE name='046_tag_ownership')`, link, tag, company), &preserved, &applied)
			if !preserved || applied {
				t.Fatalf("preserved=%v applied=%v", preserved, applied)
			}
		})
	}
}
