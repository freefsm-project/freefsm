package database

import (
	"context"
	"strings"
	"testing"
	"testing/fstest"
)

func TestInstalledAuthorizationGrantRefusal(t *testing.T) {
	ctx := context.Background()
	const drop = `DROP TRIGGER authorization_new_permission ON authorization_permissions; `
	const dropArbiter = `DROP INDEX authorization_protected_grant_action; `
	const unlock = `ALTER TABLE authorization_grants DISABLE TRIGGER authorization_grant_guard; `
	const relock = `; ALTER TABLE authorization_grants ENABLE TRIGGER authorization_grant_guard`
	for _, tc := range []struct {
		name, change, want string
	}{
		{"missing", drop, "authorization_new_permission"},
		{"disabled", `ALTER TABLE authorization_permissions DISABLE TRIGGER authorization_new_permission`, "authorization_new_permission"},
		{"replica only", `ALTER TABLE authorization_permissions ENABLE REPLICA TRIGGER authorization_new_permission`, "authorization_new_permission"},
		{"wrong function", drop + `CREATE TRIGGER authorization_new_permission AFTER INSERT ON authorization_permissions
			FOR EACH ROW EXECUTE FUNCTION authorization_lock()`, "authorization_new_permission"},
		{"conditional", drop + `CREATE TRIGGER authorization_new_permission AFTER INSERT ON authorization_permissions
			FOR EACH ROW WHEN (false) EXECUTE FUNCTION authorization_new_permission()`, "authorization_new_permission"},
		{"redirected body", `CREATE OR REPLACE FUNCTION authorization_new_permission() RETURNS trigger LANGUAGE plpgsql AS $$
			BEGIN INSERT INTO authorization_grants VALUES(2,NEW.permission,NEW.scope); RETURN NEW; END $$`, "authorization_new_permission"},
		{"renamed", `ALTER TABLE authorization_roles DISABLE TRIGGER authorization_role_guard;
			UPDATE authorization_roles SET name='private' WHERE id=1;
			ALTER TABLE authorization_roles ENABLE TRIGGER authorization_role_guard`, "Role ID 1"},
		{"redirected protection", `ALTER TABLE authorization_roles DISABLE TRIGGER authorization_role_guard;
			UPDATE authorization_roles SET protected=false WHERE id=1;
			UPDATE authorization_roles SET protected=true WHERE id=2;
			ALTER TABLE authorization_roles ENABLE TRIGGER authorization_role_guard`, "Role ID 1"},
		{"missing sealed", unlock + `DELETE FROM authorization_grants WHERE role_id=1 AND permission='audit.view'` + relock, "broadest scope"},
		{"narrower", unlock + `UPDATE authorization_grants SET scope='J' WHERE role_id=1 AND permission='job.view'` + relock, "broadest scope"},
		{"extra", dropArbiter + `INSERT INTO authorization_grants VALUES(1,'job.view','J')`, "broadest scope"},
		{"missing arbiter only", dropArbiter, "authorization_protected_grant_action"},
		{"nonunique arbiter", dropArbiter + `CREATE INDEX authorization_protected_grant_action
			ON authorization_grants(role_id,permission) WHERE role_id=1`, "authorization_protected_grant_action"},
		{"wrong arbiter predicate", dropArbiter + `CREATE UNIQUE INDEX authorization_protected_grant_action
			ON authorization_grants(role_id,permission) WHERE role_id=2`, "authorization_protected_grant_action"},
		{"wrong arbiter keys", dropArbiter + `CREATE UNIQUE INDEX authorization_protected_grant_action
			ON authorization_grants(role_id,permission,scope) WHERE role_id=1`, "authorization_protected_grant_action"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := workflowUpgradeFixture(t, "056_")
			if err := db.CheckMigrationSource(ctx); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Pool.Exec(ctx, tc.change); err != nil {
				t.Fatal(err)
			}
			snapshot := func() string {
				t.Helper()
				var state string
				mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT jsonb_build_array(
					(SELECT jsonb_agg(m ORDER BY name) FROM schema_migrations m),
					(SELECT jsonb_agg(r ORDER BY id) FROM authorization_roles r),
					(SELECT jsonb_agg(g ORDER BY role_id,permission,scope) FROM authorization_grants g)
				)::text`), &state)
				return state
			}
			before := snapshot()
			for _, check := range []func() error{
				func() error { return db.CheckMigrationSource(ctx) },
				func() error { return db.Migrate(ctx, MigrationFS()) },
			} {
				err := check()
				if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "private") {
					t.Fatalf("expected %q refusal, got %v", tc.want, err)
				}
				if snapshot() != before {
					t.Fatal("refusal changed ledger, Roles or recorded grants")
				}
			}
		})
	}
}

func TestAuthorizationGrantArbiterQuotedIdentifiers(t *testing.T) {
	ctx := context.Background()
	db := workflowUpgradeFixture(t, "056_")
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	for _, setting := range []string{"on", "off"} {
		if _, err := tx.Exec(ctx, `SET LOCAL quote_all_identifiers = `+setting); err != nil {
			t.Fatal(err)
		}
		if err := checkInstalledAuthorizationGrants(ctx, tx); err != nil {
			t.Fatalf("quote_all_identifiers=%s: %v", setting, err)
		}
	}
}

func TestAuthorizationGrantAdmission(t *testing.T) {
	ctx := context.Background()
	db := workflowUpgradeFixture(t, "056_")
	// No Job View for Role 4: keep its invalid set for explicit review.
	if _, err := db.Pool.Exec(ctx, `INSERT INTO authorization_grants VALUES(4,'job.edit','A');
		INSERT INTO authorization_permissions(permission,scope) VALUES
		('probe.view','O'),('probe.view','C'),('probe.view','J')`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx, MigrationFS()); err != nil {
		t.Fatal(err)
	}
	if err := db.CheckMigrationSource(ctx); err != nil {
		t.Fatal(err)
	}
	var preserved bool
	mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT count(*)=2 AND bool_and(
		(role_id=4 AND permission='job.edit' AND scope='A') OR
		(role_id=1 AND permission='probe.view' AND scope='J'))
		FROM authorization_grants WHERE role_id=4 OR permission='probe.view'`), &preserved)
	if !preserved {
		t.Fatal("changed unreviewed grants or granted a new permission beyond the protected Role")
	}
	if _, err := db.Pool.Exec(ctx, `ALTER TABLE authorization_permissions DISABLE TRIGGER authorization_new_permission`); err != nil {
		t.Fatal(err)
	}
	if err := db.CheckMigrationSource(ctx); err == nil || !strings.Contains(err.Error(), "authorization_new_permission") {
		t.Fatalf("current installation admitted: %v", err)
	}
}

func TestAuthorizationGrantRecheckAfterMigration(t *testing.T) {
	db := workflowUpgradeFixture(t, "056_")
	pending := fstest.MapFS{
		"999_probe.up.sql": {Data: []byte(`ALTER TABLE authorization_permissions DISABLE TRIGGER authorization_new_permission`)},
	}
	if err := db.Migrate(context.Background(), pending); err == nil || !strings.Contains(err.Error(), "authorization_new_permission") {
		t.Fatalf("expected admission refusal after trigger change, got %v", err)
	}
}
