package database

import (
	"context"
	"io/fs"
	"slices"
	"strings"
	"testing"
)

// Reproduce the previous cutover: the actual 044 SQL accepted a reviewed
// manual Void for an Invoice with an existing, normalized Payment.
func priorVoidInstallation(t *testing.T, visibility string) *DB {
	t.Helper()
	ctx := context.Background()
	db := workflowUpgradeFixture(t, "042_")
	seedLegacySettlement(t, ctx, db, `[{"amount":10,"method":"cash","date":"2020-01-01","reference":"private-receipt"}]`,
		`[{"title":"Work","quantity":1,"unit_price":10}]`, "Sent")
	if err := db.Migrate(ctx, settlementMigrationFS(t)); err != nil {
		t.Fatal(err)
	}
	const name = "044_category_status_workflows"
	sql, err := fs.ReadFile(MigrationFS(), name+".up.sql")
	if err != nil {
		t.Fatal(err)
	}
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	exec := func(query string) {
		t.Helper()
		if _, err := tx.Exec(ctx, query); err != nil {
			t.Fatal(err)
		}
	}
	switch visibility {
	case "archived":
		exec(`UPDATE invoices SET deleted_at=now()`)
	case "hidden":
		exec(`WITH source AS (
			INSERT INTO estimates(company_id,customer_id,title)
			SELECT company_id,customer_id,'Original' FROM invoices RETURNING id,company_id
		), cycle AS (
			INSERT INTO estimate_invoice_conversion_cycles(id,company_id,estimate_id,invoice_id,invoice_number,source_snapshot,converted_by,reverted_by,reverted_at)
			SELECT gen_random_uuid(),i.company_id,e.id,i.id,i.invoice_number,'{}',u.id,u.id,now()
			FROM invoices i JOIN source e USING(company_id) JOIN users u USING(company_id) RETURNING id
		) SELECT set_config('freefsm.conversion_revert_cycle',id::text,true) FROM cycle`)
		exec(`UPDATE invoices SET conversion_hidden_at=now()`)
	case "reversed":
		exec(`INSERT INTO settlement_reversals(id,company_id,operation_type,operation_id,reason,actor_id,effective_date)
			SELECT gen_random_uuid(),p.company_id,'payment',p.id,'Correction',u.id,CURRENT_DATE
			FROM invoice_payments p JOIN users u USING(company_id)`)
		exec(`SELECT settlement_set_invoice_state(id,'unpaid') FROM invoices`)
	}
	exec(`SELECT set_config('freefsm.workflow_review',(SELECT jsonb_object_agg(s.id::text,
		CASE WHEN s.id=(SELECT status_id FROM invoices) THEN 'invoice:void'
		WHEN w.object_type='invoice' THEN 'invoice:invoiced'
		WHEN w.object_type='estimate' THEN 'estimate:estimate'
		ELSE w.object_type||':pending' END)::text FROM statuses s JOIN status_workflows w ON w.id=s.workflow_id),true)`)
	exec(string(sql))
	exec(`INSERT INTO schema_migrations(name) VALUES('044_category_status_workflows')`)
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestInstalledVoidSettlementPreflight(t *testing.T) {
	ctx := context.Background()
	for _, state := range []string{"active", "archived", "hidden", "reversed"} {
		t.Run(state, func(t *testing.T) {
			db := priorVoidInstallation(t, state)
			if state == "reversed" {
				if err := db.CheckMigrationSource(ctx); err != nil {
					t.Fatal(err)
				}
				if err := db.Migrate(ctx, MigrationFS()); err != nil {
					t.Fatal(err)
				}
				if err := db.CheckMigrationSource(ctx); err != nil {
					t.Fatal(err)
				}
				// Already fully upgraded: a new contradiction must still
				// prevent admission even without a pending migration.
				if _, err := db.Pool.Exec(ctx, `INSERT INTO invoice_payments(id,company_id,customer_id,invoice_id,amount_cents,method,received_date)
					SELECT gen_random_uuid(),company_id,customer_id,id,100,'cash',CURRENT_DATE FROM invoices`); err != nil {
					t.Fatal(err)
				}
			}
			before := historyLedger(t, db)
			for _, step := range []func() error{
				func() error { return db.CheckMigrationSource(ctx) },
				func() error { return db.Migrate(ctx, MigrationFS()) },
			} {
				err := step()
				if err == nil || !strings.Contains(err.Error(), "invoice:void") || !strings.Contains(err.Error(), "review") ||
					!strings.Contains(err.Error(), "settlement") || strings.Contains(err.Error(), "private-receipt") {
					t.Fatalf("expected actionable installed Void refusal, got %v", err)
				}
				var unchanged bool
				mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT s.category_key='invoice:void' AND invoice_has_active_settlement(i.id)
					FROM invoices i JOIN statuses s ON s.id=i.status_id`), &unchanged)
				if !unchanged || !slices.Equal(before, historyLedger(t, db)) {
					t.Fatal("preflight changed historical state or migrated a blocked installation")
				}
			}
		})
	}
}
