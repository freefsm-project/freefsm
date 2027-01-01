package database

import (
	"context"
	"io/fs"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestLegacyTenantTablesMatchThrough041(t *testing.T) {
	// Read both forms used by the historical DDL, including repeated prefixes.
	add := regexp.MustCompile(`(?i)ALTER TABLE (\w+) ADD COLUMN company_id BIGINT`)
	create := regexp.MustCompile(`(?i)CREATE TABLE (?:IF NOT EXISTS )?(\w+)\s*\([^;]*?\bcompany_id\s+BIGINT`)
	migrations := MigrationFS()
	files, err := fs.Glob(migrations, "*.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	var want []string
	for _, file := range files {
		if file >= "042_" {
			continue
		}
		data, err := fs.ReadFile(migrations, file)
		if err != nil {
			t.Fatal(err)
		}
		for _, pattern := range []*regexp.Regexp{add, create} {
			for _, match := range pattern.FindAllSubmatch(data, -1) {
				want = append(want, string(match[1]))
			}
		}
	}
	slices.Sort(want)
	if len(want) != 25 || !slices.Equal(legacyTenantTables, want) {
		t.Fatalf("042 ownership lock order: got %v, through 041 DDL gives %v", legacyTenantTables, want)
	}
}

func TestLegacyTenancyExcludesPrivateTables(t *testing.T) {
	db := workflowUpgradeFixture(t, "042_")
	ctx := context.Background()
	if _, err := db.Pool.Exec(ctx, `
		CREATE TABLE private_notes(company_id bigint);
		INSERT INTO private_notes VALUES (NULL), (91);
		CREATE TABLE private_items () INHERITS (items);
		INSERT INTO private_items(name) VALUES ('Extension');
		INSERT INTO items(name) VALUES ('Catalog');
		INSERT INTO dashboard_layouts(name) VALUES ('Layout');
		INSERT INTO companies(name,slug) VALUES ('One','one')`); err != nil {
		t.Fatal(err)
	}
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if err := db.materializeLegacyTenancy(ctx, tx); err != nil {
		t.Fatal(err)
	}
	var locked bool
	mustMigrationScan(t, tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM pg_locks
		WHERE pid=pg_backend_pid() AND relation IN ('private_notes'::regclass,'private_items'::regclass))`), &locked)
	if locked {
		t.Fatal("042 accessed an unrelated table")
	}
	if _, err := tx.Exec(ctx, `INSERT INTO companies(name,slug) VALUES ('Two','two')`); err != nil {
		t.Fatal(err)
	}
	if err := db.materializeLegacyTenancy(ctx, tx); err != nil {
		t.Fatalf("private null ownership blocked multiple companies: %v", err)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx, settlementMigrationFS(t)); err != nil {
		t.Fatal(err)
	}
	var preserved bool
	mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT
		(SELECT count(*)=2 AND count(company_id)=1 AND max(company_id)=91 FROM private_notes)
		AND (SELECT company_id IS NULL FROM private_items)
		AND (SELECT company_id FROM ONLY items)=(SELECT id FROM companies)
		AND (SELECT company_id FROM dashboard_layouts)=(SELECT id FROM companies)`), &preserved)
	if !preserved {
		t.Fatal("042 changed private ownership or missed application ownership")
	}
}

func TestLegacyTenancyRejectsShadowTables(t *testing.T) {
	db := workflowUpgradeFixture(t, "042_")
	ctx := context.Background()
	for _, table := range []string{"companies", "items"} {
		t.Run(table, func(t *testing.T) {
			tx, err := db.Pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback(ctx)
			if _, err := tx.Exec(ctx, `CREATE TEMP TABLE `+table+` (company_id bigint);
				INSERT INTO `+table+` DEFAULT VALUES`); err != nil {
				t.Fatal(err)
			}
			if err := db.materializeLegacyTenancy(ctx, tx); err == nil || !strings.Contains(err.Error(), "shadowed") {
				t.Fatalf("expected refusal for shadowed %s, got %v", table, err)
			}
			var unchanged bool
			mustMigrationScan(t, tx.QueryRow(ctx, `SELECT company_id IS NULL FROM pg_temp.`+table), &unchanged)
			if !unchanged {
				t.Fatal("042 changed shadow ownership")
			}
		})
	}
}
