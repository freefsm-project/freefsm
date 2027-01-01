package database

import (
	"context"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestMigrationSourceCheckpointTime(t *testing.T) {
	ctx := context.Background()
	for cutoff, steps := range map[string][]struct{ change, want string }{
		"013_": {
			{"ALTER applied_at SET DEFAULT clock_timestamp()", "applied_at"},
		},
		"072_session_lifecycle": {
			{"ALTER applied_at DROP NOT NULL", "applied_at"},
			{"ALTER applied_at SET NOT NULL", ""},
			{"ALTER applied_at SET DEFAULT ('private-ledger-value' || now()::text)::timestamptz", "applied_at"},
			{"ALTER applied_at SET DEFAULT CURRENT_TIMESTAMP", ""},
			{"ALTER applied_at SET DEFAULT CURRENT_TIMESTAMP(6)", ""},
			{"ALTER applied_at SET DEFAULT CURRENT_TIMESTAMP(3)", "applied_at"},
			{"ALTER applied_at DROP DEFAULT", "applied_at"},
			{"ALTER applied_at SET DEFAULT transaction_timestamp()", ""},
			{"ALTER applied_at TYPE timestamp", "applied_at"},
			{"DROP COLUMN applied_at", "applied_at"},
		},
		"073_": {
			{"ALTER applied_at DROP DEFAULT", "default for NOT NULL applied_at"},
			{"DROP COLUMN applied_at", ""},
		},
	} {
		t.Run(cutoff, func(t *testing.T) {
			db := workflowUpgradeFixture(t, cutoff)
			if err := db.CheckMigrationSource(ctx); err != nil {
				t.Fatal(err)
			}
			ledger := func() string {
				t.Helper()
				var snapshot string
				if err := db.Pool.QueryRow(ctx, `SELECT jsonb_agg(to_jsonb(m) ORDER BY name)::text
					FROM schema_migrations m`).Scan(&snapshot); err != nil {
					t.Fatal(err)
				}
				return snapshot
			}
			for _, tc := range steps {
				if _, err := db.Pool.Exec(ctx, "ALTER TABLE schema_migrations "+tc.change); err != nil {
					t.Fatal(err)
				}
				before := ledger()
				err := db.CheckMigrationSource(ctx)
				if (err == nil) != (tc.want == "") || err != nil &&
					(!strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "private-ledger-value")) {
					t.Fatalf("%s: expected safe diagnostic containing %q, got %v", tc.change, tc.want, err)
				}
				if ledger() != before {
					t.Fatal("source inspection changed the ledger")
				}
			}
		})
	}
}

func TestMigrationSourceCheckpointTimeFunctionIdentity(t *testing.T) {
	ctx := context.Background()
	for _, setting := range []string{"on", "off"} {
		t.Run(setting, func(t *testing.T) {
			db := workflowUpgradeFixture(t, "013_")
			var schema string
			if err := db.Pool.QueryRow(ctx, `SELECT quote_ident(current_schema())`).Scan(&schema); err != nil {
				t.Fatal(err)
			}
			config := db.Pool.Config()
			config.ConnConfig.RuntimeParams["quote_all_identifiers"] = setting
			config.ConnConfig.RuntimeParams["search_path"] = schema + ",pg_catalog"
			pool, err := pgxpool.NewWithConfig(ctx, config)
			if err != nil {
				t.Fatal(err)
			}
			defer pool.Close()
			reader := &DB{Pool: pool}
			exec := func(sql string) {
				t.Helper()
				if _, err := pool.Exec(ctx, sql); err != nil {
					t.Fatal(err)
				}
			}
			for _, name := range []string{"now", "transaction_timestamp"} {
				exec(`ALTER TABLE schema_migrations ALTER applied_at SET DEFAULT pg_catalog.` + name + `()`)
				if err := reader.CheckMigrationSource(ctx); err != nil {
					t.Fatalf("built-in %s: %v", name, err)
				}
				exec(`CREATE FUNCTION ` + schema + `.` + name + `() RETURNS timestamptz
					LANGUAGE sql AS $$ SELECT pg_catalog.clock_timestamp() $$`)
				if err := reader.CheckMigrationSource(ctx); err != nil {
					t.Fatalf("hidden built-in %s: %v", name, err)
				}
				exec(`ALTER TABLE schema_migrations ALTER applied_at SET DEFAULT ` + schema + `.` + name + `()`)
				if err := reader.CheckMigrationSource(ctx); err == nil || !strings.Contains(err.Error(), "applied_at") {
					t.Fatalf("expected rejection of application %s, got %v", name, err)
				}
				exec(`ALTER TABLE schema_migrations ALTER applied_at SET DEFAULT CURRENT_TIMESTAMP(6)`)
				exec(`DROP FUNCTION ` + schema + `.` + name + `()`)
			}
		})
	}
}
