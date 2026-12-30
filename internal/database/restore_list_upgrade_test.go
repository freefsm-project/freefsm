package database

import (
	"errors"
	"io/fs"
	"os"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/jackc/pgx/v5/pgconn"
	"golang.org/x/crypto/bcrypt"
)

func TestRestoreAndListMigrationParents(t *testing.T) {
	dsn := os.Getenv("FREEFSM_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set FREEFSM_TEST_DATABASE_URL")
	}
	for parent, installed := range map[string][]string{
		"restore": {"126_online_execution_fence", "127_restore_email_policy"},
		"list":    {"126_list_state"},
	} {
		t.Run(parent, func(t *testing.T) {
			db, ctx := activityMigrationDatabaseThrough048(t, dsn)
			files := fstest.MapFS{}
			add := func(name string) {
				t.Helper()
				data, err := fs.ReadFile(MigrationFS(), name)
				if err != nil {
					t.Fatal(err)
				}
				files[name] = &fstest.MapFile{Data: data}
			}
			entries, err := fs.ReadDir(MigrationFS(), ".")
			if err != nil {
				t.Fatal(err)
			}
			for _, entry := range entries {
				if entry.Name() < "126_" {
					add(entry.Name())
				}
			}
			for _, name := range installed {
				add(name + ".up.sql")
			}
			if err := db.Migrate(ctx, files); err != nil {
				t.Fatal(err)
			}
			if err := db.CheckMigrationSource(ctx); err != nil {
				t.Fatalf("canonical parent rejected: %v", err)
			}
			if parent == "list" {
				hash, err := bcrypt.GenerateFromPassword([]byte("list-upgrade-fixture"), bcrypt.MinCost)
				if err != nil {
					t.Fatal(err)
				}
				var companyID, userID int64
				err = db.Pool.QueryRow(ctx, `INSERT INTO users(company_id,email,password_hash,name,role,authorization_role_id)
					SELECT company_id,'list@example.test',$1,'List fixture','admin',1 FROM company_settings
					RETURNING company_id,id`, string(hash)).Scan(&companyID, &userID)
				if err != nil {
					t.Fatal(err)
				}
				const firstSave = `INSERT INTO list_states(company_id,user_id,list_key,values_query)
					VALUES($1,$2,'jobs','q=fictional') ON CONFLICT DO NOTHING RETURNING revision`
				var revision int64
				for _, constraint := range []string{
					`UNIQUE (user_id, list_key) DEFERRABLE`,
					`EXCLUDE USING btree (list_key WITH =) DEFERRABLE`,
				} {
					if _, err := db.Pool.Exec(ctx, `ALTER TABLE list_states ADD CONSTRAINT extra_arbiter `+constraint); err != nil {
						t.Fatal(err)
					}
					err := db.Pool.QueryRow(ctx, firstSave, companyID, userID).Scan(&revision)
					var pgErr *pgconn.PgError
					if !errors.As(err, &pgErr) || pgErr.Code != "55000" {
						t.Fatalf("first save with %s: expected SQLSTATE 55000, got %v", constraint, err)
					}
					if err := db.CheckMigrationSource(ctx); err == nil || !strings.Contains(err.Error(), "list_states uniqueness") {
						t.Fatalf("expected rejection of %s alongside primary key, got %v", constraint, err)
					}
					if _, err := db.Pool.Exec(ctx, `ALTER TABLE list_states DROP CONSTRAINT extra_arbiter`); err != nil {
						t.Fatal(err)
					}
					if err := db.CheckMigrationSource(ctx); err != nil {
						t.Fatalf("canonical list parent rejected after removing %s: %v", constraint, err)
					}
				}
				if err := db.Pool.QueryRow(ctx, firstSave, companyID, userID).Scan(&revision); err != nil || revision != 1 {
					t.Fatalf("canonical first save: revision=%d, err=%v", revision, err)
				}
				if _, err := db.Pool.Exec(ctx, `ALTER TABLE list_states ALTER COLUMN revision DROP DEFAULT`); err != nil {
					t.Fatal(err)
				}
				if err := db.CheckMigrationSource(ctx); err == nil || !strings.Contains(err.Error(), "list_states.revision") {
					t.Fatalf("expected rejection of missing initial revision, got %v", err)
				}
				if _, err := db.Pool.Exec(ctx, `ALTER TABLE list_states ALTER COLUMN revision SET DEFAULT 1`); err != nil {
					t.Fatal(err)
				}
				if _, err := db.Pool.Exec(ctx, `ALTER TABLE list_states DROP CONSTRAINT list_states_pkey`); err != nil {
					t.Fatal(err)
				}
				if err := db.CheckMigrationSource(ctx); err == nil || !strings.Contains(err.Error(), "list_states uniqueness") {
					t.Fatalf("expected rejection of missing first-save uniqueness, got %v", err)
				}
				if _, err := db.Pool.Exec(ctx, `CREATE UNIQUE INDEX list_identity ON list_states(user_id,list_key,company_id)`); err != nil {
					t.Fatal(err)
				}
				if err := db.CheckMigrationSource(ctx); err != nil {
					t.Fatalf("equivalent list identity rejected: %v", err)
				}
			}
			for range 2 {
				if err := db.Migrate(ctx, MigrationFS()); err != nil {
					t.Fatal(err)
				}
				var complete bool
				err := db.Pool.QueryRow(ctx, `SELECT count(*)=3 AND
					to_regclass('list_states') IS NOT NULL AND to_regclass('restore_email_policy') IS NOT NULL
					AND (SELECT count(*) FROM information_schema.columns WHERE table_schema=current_schema()
						AND table_name='online_save_actions' AND column_name IN ('execution_token','execution_fenced','execution_review'))=3
					FROM schema_migrations WHERE name IN ('126_list_state','126_online_execution_fence','127_restore_email_policy')`).Scan(&complete)
				if err != nil || !complete {
					t.Fatalf("incomplete combined installation: %v", err)
				}
			}
		})
	}
}
