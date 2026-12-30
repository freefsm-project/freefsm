package database

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/freefsm-project/freefsm/internal/credentials"
)

func TestUpgradeLedgerPreflight(t *testing.T) {
	ctx := context.Background()
	db := workflowUpgradeFixture(t, "") // Empty schema and ledger only.
	var superuser bool
	if err := db.Pool.QueryRow(ctx, `SELECT rolsuper FROM pg_roles WHERE rolname=current_user`).Scan(&superuser); err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct{ sql, want string }{
		{"ALTER TABLE schema_migrations SET UNLOGGED", "unsupported migration ledger"},
		{"ALTER TABLE schema_migrations SET LOGGED", ""},
		{"ALTER TABLE schema_migrations ALTER name TYPE varchar(12)", "unsupported migration ledger"},
		{"ALTER TABLE schema_migrations ALTER name TYPE varchar(255)", ""},
		{"REVOKE INSERT ON schema_migrations FROM CURRENT_USER", "INSERT privilege"},
		{"GRANT INSERT ON schema_migrations TO CURRENT_USER", ""},
	} {
		if superuser && step.want == "INSERT privilege" {
			continue // Superusers bypass REVOKE.
		}
		if _, err := db.Pool.Exec(ctx, step.sql); err != nil {
			t.Fatal(err)
		}
		err := db.CheckMigrationSource(ctx)
		if (err == nil) != (step.want == "") || (err != nil && !strings.Contains(err.Error(), step.want)) {
			t.Fatalf("%s: want %q, got %v", step.sql, step.want, err)
		}
	}
}

func TestUpgradeLedgerTriggerRollbackAndRetry(t *testing.T) {
	ctx := context.Background()
	db := workflowUpgradeFixture(t, "")
	files := fstest.MapFS{
		"001_first.up.sql":  &fstest.MapFile{Data: []byte("CREATE TABLE first_step(id int)")},
		"002_second.up.sql": &fstest.MapFile{Data: []byte("CREATE TABLE second_step(id int)")},
	}
	var intact bool
	for _, fault := range []struct{ trigger, body, diagnostic string }{
		{"TRIGGER checkpoint_fault BEFORE INSERT ON schema_migrations", "RETURN NULL;", "no rows"},
		{"TRIGGER checkpoint_fault BEFORE INSERT ON schema_migrations", "NEW.name := 'rewritten';", "returned a different name"},
		{"TRIGGER checkpoint_fault AFTER INSERT ON schema_migrations", "DELETE FROM schema_migrations WHERE name=NEW.name;", "verify checkpoint"},
		{"TRIGGER checkpoint_fault AFTER INSERT ON schema_migrations", "UPDATE schema_migrations SET name='rewritten' WHERE name=NEW.name;", "verify checkpoint"},
		{"CONSTRAINT TRIGGER checkpoint_fault AFTER INSERT ON schema_migrations DEFERRABLE INITIALLY DEFERRED", "DELETE FROM schema_migrations WHERE name=NEW.name;", "verify checkpoint"},
		{"TRIGGER checkpoint_fault AFTER INSERT ON schema_migrations", "DELETE FROM schema_migrations WHERE name='001_first';", "unexpected migration ledger changes"},
		{"TRIGGER checkpoint_fault AFTER INSERT ON schema_migrations", "UPDATE schema_migrations SET name='renamed' WHERE name='001_first';", "unexpected migration ledger changes"},
		{"CONSTRAINT TRIGGER checkpoint_fault AFTER INSERT ON schema_migrations DEFERRABLE INITIALLY DEFERRED", "UPDATE schema_migrations SET applied_at=applied_at + interval '1 day' WHERE name='001_first';", "unexpected migration ledger changes"},
		{"TRIGGER checkpoint_fault AFTER INSERT ON schema_migrations", "UPDATE schema_migrations SET applied_at=applied_at + interval '1 day' WHERE name=NEW.name;", "unexpected migration ledger changes"},
		{"CONSTRAINT TRIGGER checkpoint_fault AFTER INSERT ON schema_migrations DEFERRABLE INITIALLY DEFERRED", "INSERT INTO schema_migrations(name) VALUES ('003_extra');", "unexpected migration ledger changes"},
	} {
		_, err := db.Pool.Exec(ctx, `CREATE OR REPLACE FUNCTION alter_checkpoint() RETURNS trigger LANGUAGE plpgsql AS $$
			BEGIN
				`+fault.body+`
				RETURN NEW;
			END $$;
			CREATE `+fault.trigger+`
			FOR EACH ROW WHEN (NEW.name='002_second') EXECUTE FUNCTION alter_checkpoint()`)
		if err != nil {
			t.Fatal(err)
		}
		if err := db.Migrate(ctx, files); err == nil || !strings.Contains(err.Error(), "record migration 002_second") ||
			!strings.Contains(err.Error(), fault.diagnostic) {
			t.Fatalf("%s %s: %v", fault.trigger, fault.body, err)
		}
		if err := db.Pool.QueryRow(ctx, `SELECT to_regclass('first_step') IS NOT NULL
			AND to_regclass('second_step') IS NULL AND array_agg(name)=ARRAY['001_first']
			FROM schema_migrations`).Scan(&intact); err != nil || !intact {
			t.Fatalf("failed step or earlier checkpoint inconsistent: %v", err)
		}
		if _, err := db.Pool.Exec(ctx, `DROP TRIGGER checkpoint_fault ON schema_migrations`); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Migrate(ctx, files); err != nil {
		t.Fatal(err)
	}
	if err := db.Pool.QueryRow(ctx, `SELECT to_regclass('second_step') IS NOT NULL
		AND array_agg(name ORDER BY name)=ARRAY['001_first','002_second'] FROM schema_migrations`).Scan(&intact); err != nil || !intact {
		t.Fatalf("retry incomplete: %v", err)
	}
}

func TestUpgradeLedgerPreservesLegacyGap(t *testing.T) {
	ctx := context.Background()
	db := workflowUpgradeFixture(t, "")
	if _, err := db.Pool.Exec(ctx, `ALTER TABLE schema_migrations DROP COLUMN applied_at;
		ALTER TABLE schema_migrations ALTER name TYPE varchar(255);
		INSERT INTO schema_migrations(name) VALUES ('001_first'), ('003_third')`); err != nil {
		t.Fatal(err)
	}
	files := fstest.MapFS{
		"002_second.up.sql": &fstest.MapFile{Data: []byte("CREATE TABLE second_step(id int)")},
	}
	if err := db.Migrate(ctx, files); err != nil {
		t.Fatal(err)
	}
	var intact bool
	if err := db.Pool.QueryRow(ctx, `SELECT to_regclass('second_step') IS NOT NULL
		AND array_agg(name::text ORDER BY name)=ARRAY['001_first','002_second','003_third']
		FROM schema_migrations`).Scan(&intact); err != nil || !intact {
		t.Fatalf("legacy gap repair changed inherited history: %v", err)
	}
}

func TestUpgradeIntegrationPreflightCredentialKeys(t *testing.T) {
	ctx := context.Background()
	db := workflowUpgradeFixture(t, "")
	const password = "fictional-mail-canary"
	correct := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("a", 32)))
	wrong := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("b", 32)))
	t.Setenv("FREEFSM_CREDENTIAL_KEYS", correct)
	sealed, err := credentials.Seal(password)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `CREATE TABLE company_settings(id bigint PRIMARY KEY, smtp_password text NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO company_settings VALUES(1,$1)`, sealed); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, key string }{{"missing", ""}, {"wrong", wrong}, {"correct", correct}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("FREEFSM_CREDENTIAL_KEYS", tc.key)
			warnings, err := db.IntegrationPreflight(ctx)
			if len(warnings) != 0 {
				t.Fatal("unexpected credential warnings")
			}
			if tc.key == correct {
				if err != nil {
					t.Fatal("correct key rejected")
				}
			} else if !errors.Is(err, credentials.ErrKey) || err.Error() != "mail settings 1: "+credentials.ErrKey.Error() {
				t.Fatal("expected only the settings ID and safe key diagnostic")
			}
			var stored string
			if err := db.Pool.QueryRow(ctx, `SELECT smtp_password FROM company_settings WHERE id=1`).Scan(&stored); err != nil || stored != sealed {
				t.Fatal("preflight failed to preserve the encrypted credential")
			}
		})
	}
}

func TestUpgradeSMTPMappingAndVisibility(t *testing.T) {
	ctx := context.Background()
	db := workflowUpgradeFixture(t, "")
	_, err := db.Pool.Exec(ctx, `CREATE TABLE company_settings(id bigint, smtp_password text NOT NULL);
		INSERT INTO company_settings VALUES(1,'synthetic');
		ALTER TABLE company_settings ENABLE ROW LEVEL SECURITY;
		ALTER TABLE company_settings FORCE ROW LEVEL SECURITY`)
	if err != nil {
		t.Fatal(err)
	}
	var bypass bool
	if err := db.Pool.QueryRow(ctx, `SELECT rolsuper OR rolbypassrls FROM pg_roles WHERE rolname=current_user`).Scan(&bypass); err != nil {
		t.Fatal(err)
	}
	if !bypass {
		if _, err := db.IntegrationPreflight(ctx); err == nil || !strings.Contains(err.Error(), "unfiltered access") {
			t.Fatalf("filtered credential inventory: %v", err)
		}
	}
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if err := checkMigrationMarkers(ctx, tx, nil); err == nil || !strings.Contains(err.Error(), "company_settings.smtp_password") {
		t.Fatalf("unrecorded SMTP column: %v", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO schema_migrations(name) VALUES('012_smtp_settings')`); err != nil {
		t.Fatal(err)
	}
	if err := checkMigrationMarkers(ctx, tx, nil); err == nil || !strings.Contains(err.Error(), "company_settings.smtp_from") {
		t.Fatalf("partial SMTP mapping: %v", err)
	}
}
