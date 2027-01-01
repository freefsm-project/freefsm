package database

import (
	"io/fs"
	"os"
	"strings"
	"testing"
	"testing/fstest"
)

func TestSettlement042ReconcilesBeforeCommit(t *testing.T) {
	dsn := os.Getenv("FREEFSM_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set FREEFSM_TEST_DATABASE_URL to run PostgreSQL migration tests")
	}
	db, ctx := migrationDatabaseThrough041(t, dsn)
	const payments = `[
		{"amount":5,"method":"cash","date":"2020-01-03","actor_id":null,"created_at":null},
		{"id":"50000000-0000-4000-8000-000000000017","amount":70,"method":"check","date":"2020-01-01","reference":"A"},
		{"id":"paper","amount":50,"method":"transfer","date":"2020-01-01","created_at":"2020-01-02T01:02:03-05:00"}
	]`
	id := seedLegacySettlement(t, ctx, db, payments, `[{"title":"Work","quantity":1,"unit_price":100}]`, "Sent")
	if _, err := db.Pool.Exec(ctx, `UPDATE invoices SET deleted_at=now() WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	const file = "042_normalized_invoice_settlement.up.sql"
	sql, err := fs.ReadFile(MigrationFS(), file)
	if err != nil {
		t.Fatal(err)
	}
	// Only the disposable fixture sees these alternate producers. Each keeps
	// the receipt count, gross amount and paid projection unchanged.
	for _, tc := range []struct{ name, change string }{
		{"reference", `UPDATE settlement_migration_payments SET reference='B' WHERE ordinal=2`},
		{"invented entry", `UPDATE settlement_migration_payments SET created_at=now() WHERE ordinal=1`},
		{"lost explicit null", `UPDATE settlement_migration_payments SET source=source-'actor_id' WHERE ordinal=1`},
		{"wrong split", `UPDATE settlement_migration_invoice_totals SET total_cents=total_cents+1`},
		{"wrong same-day order", `UPDATE settlement_migration_payments SET ordinal=4 WHERE ordinal=2`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := fstest.MapFS{file: &fstest.MapFile{Data: []byte(tc.change + ";\n" + string(sql))}}
			err := db.Migrate(ctx, files)
			if err == nil || !strings.Contains(err.Error(), "differ from staged records") {
				t.Fatalf("expected reconciliation refusal, got %v", err)
			}
			var retained bool
			if err := db.Pool.QueryRow(ctx, `SELECT payments=$2::jsonb AND deleted_at IS NOT NULL
				AND NOT EXISTS (SELECT FROM schema_migrations WHERE name='042_normalized_invoice_settlement')
				AND to_regclass('invoice_payments') IS NULL
				AND to_regclass('settlement_migration_payments') IS NULL
				AND to_regclass('settlement_migration_invoice_totals') IS NULL
				FROM invoices WHERE id=$1`, id, payments).Scan(&retained); err != nil || !retained {
				t.Fatalf("042 rollback retained source=%v err=%v", retained, err)
			}
		})
	}
	if err := db.Migrate(ctx, settlementMigrationFS(t)); err != nil {
		t.Fatal(err)
	}
	var correct bool
	if err := db.Pool.QueryRow(ctx, `SELECT count(*)=3 AND bool_and(CASE p.legacy_receipt_id
		WHEN '50000000-0000-4000-8000-000000000017' THEN a.amount_cents=7000 AND c.id IS NULL
		WHEN 'paper' THEN a.amount_cents=3000 AND c.original_amount_cents=2000
			AND p.created_at='2020-01-02T06:02:03Z'
		ELSE p.legacy_receipt_id IS NULL AND p.created_at IS NULL AND p.actor_id IS NULL
			AND a.payment_id IS NULL AND c.original_amount_cents=500
			AND e.source=$2::jsonb->0 AND e.review_issues='["actor_unknown","entry_time_unknown","receipt_identity_unknown"]'
		END IS TRUE)
		FROM invoice_payments p JOIN settlement_legacy_evidence e ON e.payment_id=p.id
		LEFT JOIN payment_invoice_allocations a ON a.payment_id=p.id
		LEFT JOIN customer_credits c ON c.source_payment_id=p.id
		WHERE p.invoice_id=$1`, id, payments).Scan(&correct); err != nil || !correct {
		t.Fatalf("archived receipt reconciliation=%v err=%v", correct, err)
	}
}
