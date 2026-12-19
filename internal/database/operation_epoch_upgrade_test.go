package database

import (
	"io/fs"
	"os"
	"strings"
	"testing"
	"testing/fstest"
)

func TestOperationEpochMigrationSource(t *testing.T) {
	dsn := os.Getenv("FREEFSM_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set FREEFSM_TEST_DATABASE_URL")
	}
	db, ctx := activityMigrationDatabaseThrough048(t, dsn)
	// Install the complete 127 parent through the runner, including both 126 peers.
	parent := fstest.MapFS{}
	names, err := fs.Glob(MigrationFS(), "*.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if name >= "128_" {
			continue
		}
		data, err := fs.ReadFile(MigrationFS(), name)
		if err != nil {
			t.Fatal(err)
		}
		parent[name] = &fstest.MapFile{Data: data}
	}
	if err := db.Migrate(ctx, parent); err != nil {
		t.Fatal(err)
	}
	accept := func() {
		t.Helper()
		if err := db.CheckMigrationSource(ctx); err != nil {
			t.Fatal(err)
		}
	}
	exec := func(sql string) {
		t.Helper()
		if _, err := db.Pool.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	reject := func(marker string) {
		t.Helper()
		err := db.CheckMigrationSource(ctx)
		if err == nil || !strings.Contains(err.Error(), "128_operation_recovery_epoch disagrees with "+marker) {
			t.Fatalf("expected epoch marker rejection for %s, got %v", marker, err)
		}
	}
	accept()
	const column = "operation_admissions.observed_epoch"
	exec(`ALTER TABLE operation_admissions ADD COLUMN observed_epoch uuid NOT NULL DEFAULT gen_random_uuid()`)
	reject(column)
	exec(`ALTER TABLE operation_admissions DROP COLUMN observed_epoch`)
	const routine = "operation_observation_epoch()"
	exec(`CREATE FUNCTION operation_observation_epoch() RETURNS uuid LANGUAGE sql STABLE
		AS $$ SELECT epoch FROM session_instance WHERE singleton $$`)
	reject(routine)
	exec(`DROP FUNCTION operation_observation_epoch()`)
	accept()
	if err := db.Migrate(ctx, MigrationFS()); err != nil {
		t.Fatal(err)
	}
	accept()
	exec(`ALTER TABLE operation_admissions RENAME observed_epoch TO retained_epoch`)
	reject(column)
	exec(`ALTER TABLE operation_admissions ADD COLUMN observed_epoch text NOT NULL DEFAULT operation_observation_epoch()::text`)
	reject(column)
	exec(`ALTER TABLE operation_admissions DROP COLUMN observed_epoch`)
	exec(`ALTER TABLE operation_admissions RENAME retained_epoch TO observed_epoch`)
	accept()
	exec(`ALTER TABLE operation_admissions ALTER COLUMN observed_epoch DROP NOT NULL`)
	reject(column)
	exec(`ALTER TABLE operation_admissions ALTER COLUMN observed_epoch SET NOT NULL`)
	exec(`ALTER TABLE operation_admissions ALTER COLUMN observed_epoch DROP DEFAULT`)
	reject(column)
	exec(`ALTER TABLE operation_admissions ALTER COLUMN observed_epoch SET DEFAULT gen_random_uuid()`)
	reject(column)
	exec(`ALTER TABLE operation_admissions ALTER COLUMN observed_epoch SET DEFAULT operation_observation_epoch()`)
	accept()
	exec(`ALTER FUNCTION operation_observation_epoch() RENAME TO retained_epoch`)
	reject(routine)
	exec(`ALTER FUNCTION retained_epoch() RENAME TO operation_observation_epoch`)
	exec(`ALTER FUNCTION operation_observation_epoch() IMMUTABLE`)
	reject(routine)
	exec(`ALTER FUNCTION operation_observation_epoch() STABLE`)
	accept()
}
