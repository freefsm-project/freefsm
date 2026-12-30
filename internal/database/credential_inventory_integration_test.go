package database

import (
	"context"
	"strings"
	"testing"

	"github.com/freefsm-project/freefsm/internal/credentials"
)

func TestCredentialMaintenanceFinalInventory(t *testing.T) {
	ctx := context.Background()
	t.Setenv("FREEFSM_CREDENTIAL_KEYS", "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=")
	const restore = `UPDATE company_settings SET smtp_password=OLD.smtp_password WHERE id=OLD.id;`
	for _, tc := range []struct {
		name, trigger, body string
	}{
		{"success", "", ""},
		{"duplicate ID", "", ""},
		{"suppressed update", "CREATE TRIGGER fault BEFORE UPDATE ON company_settings", `RETURN NULL;`},
		{"after restore", "CREATE TRIGGER fault AFTER UPDATE ON company_settings", restore},
		{"deferred restore", "CREATE CONSTRAINT TRIGGER fault AFTER UPDATE ON company_settings DEFERRABLE INITIALLY DEFERRED", restore},
		{"untouched row", "CREATE TRIGGER fault AFTER UPDATE ON company_settings", `UPDATE company_settings SET smtp_password='fictional-change' WHERE id=2;`},
		{"extra row", "CREATE TRIGGER fault AFTER UPDATE ON company_settings", `INSERT INTO company_settings VALUES (3,'');`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := workflowUpgradeFixture(t, "")
			exec := func(sql string) {
				t.Helper()
				if _, err := db.Pool.Exec(ctx, sql); err != nil {
					t.Fatal(err)
				}
			}
			exec(`CREATE TABLE company_settings (id bigint NOT NULL, smtp_password text NOT NULL);
				INSERT INTO company_settings VALUES (1,'fictional-mail'), (2,'')`)
			inventory, err := db.CredentialMaintenance(ctx, "inventory", nil)
			if err != nil || len(inventory) != 2 {
				t.Fatalf("inventory failed: %v", err)
			}
			review := LegacyCredentialReview{ID: 1, Revision: inventory[0].Revision, Source: "pre-v1-smtp-plaintext", ExpectedPassword: "fictional-mail"}
			if tc.name == "duplicate ID" {
				exec(`UPDATE company_settings SET id=1 WHERE id=2`)
				if _, err := db.CredentialMaintenance(ctx, "inventory", nil); err == nil {
					t.Fatal("inventory accepted duplicate IDs")
				}
			}
			if tc.trigger != "" {
				exec(`CREATE FUNCTION inject_fault() RETURNS trigger LANGUAGE plpgsql AS $$
					BEGIN ` + tc.body + ` RETURN NEW; END; $$;
					` + tc.trigger + ` FOR EACH ROW WHEN (OLD.smtp_password='fictional-mail') EXECUTE FUNCTION inject_fault()`)
			}
			snapshot := func() string {
				t.Helper()
				var result string
				if err := db.Pool.QueryRow(ctx, `SELECT json_agg(s ORDER BY id, smtp_password)::text FROM company_settings s`).Scan(&result); err != nil {
					t.Fatal("cannot read settings snapshot")
				}
				return result
			}
			before := snapshot()
			_, err = db.CredentialMaintenance(ctx, "migrate", []LegacyCredentialReview{review})
			if tc.name != "success" {
				if err == nil || strings.Contains(err.Error(), "fictional") || strings.Contains(err.Error(), "aesgcm:") {
					t.Fatal("expected a sanitized maintenance failure")
				}
				if snapshot() != before {
					t.Fatal("failed maintenance changed settings")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var values []string
			if err := db.Pool.QueryRow(ctx, `SELECT array_agg(smtp_password ORDER BY id) FROM company_settings`).Scan(&values); err != nil || len(values) != 2 || values[1] != "" {
				t.Fatal("unexpected settings after migration")
			}
			if plain, err := credentials.OpenActive(values[0]); err != nil || plain != review.ExpectedPassword {
				t.Fatal("migrated credential did not round-trip")
			}
		})
	}
}
