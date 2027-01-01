package database

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"

	"github.com/freefsm-project/freefsm/internal/credentials"
)

func TestUpgradePreflightFileEvidenceMarkers(t *testing.T) {
	ctx := context.Background()
	db := workflowUpgradeFixture(t, "")
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	for _, step := range []struct{ sql, want string }{
		{`CREATE TABLE files(file_path text NOT NULL);
			INSERT INTO schema_migrations(name) VALUES ('025_files')`, "025_files disagrees with files.file_size"},
		{`ALTER TABLE files ADD file_size bigint NOT NULL`, ""},
		{`ALTER TABLE files ALTER file_path DROP NOT NULL`, "025_files disagrees with files.file_path"},
		{`ALTER TABLE files ALTER file_path SET NOT NULL, ADD sha256 text`, "058_file_publication disagrees with files.sha256"},
		{`ALTER TABLE files DROP sha256, ADD revision bigint NOT NULL DEFAULT 1,
			ADD removed_at timestamptz, ADD removed_by bigint;
			INSERT INTO schema_migrations(name) VALUES ('058_file_publication')`, "058_file_publication disagrees with files.sha256"},
		{`ALTER TABLE files ADD sha256 text`, ""},
		{`ALTER TABLE files ALTER revision DROP NOT NULL`, "058_file_publication disagrees with files.revision"},
		{`ALTER TABLE files ALTER revision SET NOT NULL, ALTER removed_at TYPE timestamp`, "058_file_publication disagrees with files.removed_at"},
		{`ALTER TABLE files ALTER removed_at TYPE timestamptz, ALTER removed_by TYPE integer`, "058_file_publication disagrees with files.removed_by"},
	} {
		if _, err := tx.Exec(ctx, step.sql); err != nil {
			t.Fatal(err)
		}
		err := checkMigrationMarkers(ctx, tx, nil)
		if (err == nil) != (step.want == "") || (err != nil && !strings.Contains(err.Error(), step.want)) {
			t.Fatalf("%s: want %q, got %v", step.sql, step.want, err)
		}
	}
}

func TestCheckMigrationSourceRejectsFilteredOwner(t *testing.T) {
	ctx := context.Background()
	db := workflowUpgradeFixture(t, "002_") // Current embedded 001; later migrations pending.
	var bypass bool
	mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT rolsuper OR rolbypassrls FROM pg_roles WHERE rolname=current_user`), &bypass)
	if bypass {
		t.Skip("requires a disposable database role subject to forced row security")
	}
	if _, err := db.Pool.Exec(ctx, `ALTER TABLE users ENABLE ROW LEVEL SECURITY`); err != nil {
		t.Fatal(err)
	}
	if err := db.CheckMigrationSource(ctx); err != nil {
		t.Fatalf("owner without forced row security: %v", err)
	}
	if _, err := db.Pool.Exec(ctx, `ALTER TABLE users FORCE ROW LEVEL SECURITY`); err != nil {
		t.Fatal(err)
	}
	if err := db.CheckMigrationSource(ctx); err == nil || !strings.Contains(err.Error(), "unfiltered access to application tables") {
		t.Fatalf("filtered owner: %v", err)
	}
}

func TestIntegrationPreflightRejectsAmbiguousSettings(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct{ name, sql, want string }{
		{"duplicate", `INSERT INTO company_settings VALUES (2,'')`, "duplicate mail settings ID"},
		{"null", `UPDATE company_settings SET smtp_password=NULL WHERE id=1`, "mail settings 1: unexpected NULL SMTP password"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := workflowUpgradeFixture(t, "")
			if _, err := db.Pool.Exec(ctx, `CREATE TABLE company_settings(id bigint NOT NULL, smtp_password text);
				INSERT INTO company_settings VALUES (1,''), (2,'')`); err != nil {
				t.Fatal(err)
			}
			if _, err := db.IntegrationPreflight(ctx); err != nil {
				t.Fatalf("distinct settings with empty passwords: %v", err)
			}
			if _, err := db.Pool.Exec(ctx, tc.sql); err != nil {
				t.Fatal(err)
			}
			warnings, err := db.IntegrationPreflight(ctx)
			if len(warnings) != 0 || err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected %q without warnings, got %v, %v", tc.want, warnings, err)
			}
		})
	}
}

func TestUpgradePreflightMigrationPrivileges(t *testing.T) {
	for _, tc := range []struct {
		name       string
		privileges migrationPrivileges
		workflow   bool
		want       string
	}{
		{"non-owner", migrationPrivileges{canCreateTemp: true}, true, "ownership"},
		{"filtered owner", migrationPrivileges{ownsRelations: true, filtered: true, canCreateTemp: true}, true, "unfiltered access"},
		{"filtered after workflow", migrationPrivileges{ownsRelations: true, filtered: true}, false, "unfiltered access"},
		{"workflow needs temp", migrationPrivileges{ownsRelations: true}, true, "TEMP privilege"},
		{"after workflow", migrationPrivileges{ownsRelations: true}, false, ""},
		{"workflow ready", migrationPrivileges{ownsRelations: true, canCreateTemp: true}, true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.privileges.check(tc.workflow)
			if (err == nil) != (tc.want == "") || (err != nil && !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("want diagnostic %q, got %v", tc.want, err)
			}
		})
	}
}

func TestUpgradePreflightSettingsIdentityAndNullability(t *testing.T) {
	empty := ""
	previous := int64(0)
	if err := checkSettingsCredential(0, nil, false, nil); err != nil {
		t.Fatalf("pre-012 settings: %v", err)
	}
	if err := checkSettingsCredential(1, &previous, true, &empty); err != nil {
		t.Fatalf("empty optional credential: %v", err)
	}
	if err := checkSettingsCredential(0, &previous, true, &empty); err == nil || !strings.Contains(err.Error(), "duplicate mail settings ID") {
		t.Fatalf("duplicate settings: %v", err)
	}
	if err := checkSettingsCredential(1, &previous, true, nil); err == nil || !strings.Contains(err.Error(), "NULL SMTP password") {
		t.Fatalf("unexpected null: %v", err)
	}
}

func TestUpgradePreflightSettingsRetainedKey(t *testing.T) {
	original := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("a", 32)))
	active := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("b", 32)))
	t.Setenv("FREEFSM_CREDENTIAL_KEYS", original)
	sealed, err := credentials.Seal("fictional-mail-canary")
	if err != nil {
		t.Fatal(err)
	}
	before := sealed
	for _, keys := range []string{"", active} {
		t.Setenv("FREEFSM_CREDENTIAL_KEYS", keys)
		err := checkSettingsCredential(7, nil, true, &sealed)
		if !errors.Is(err, credentials.ErrKey) || err.Error() != "mail settings 7: "+credentials.ErrKey.Error() {
			t.Fatal("expected only settings ID and safe key diagnostic")
		}
	}
	t.Setenv("FREEFSM_CREDENTIAL_KEYS", active+","+original)
	if err := checkSettingsCredential(7, nil, true, &sealed); err != nil || sealed != before {
		t.Fatal("preflight must accept and preserve a credential readable with a retained key")
	}
}
