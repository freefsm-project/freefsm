package database

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReviewedVoidSettlementWaitsForTenancy(t *testing.T) {
	db := workflowUpgradeFixture(t, "042_")
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	id := seedLegacySettlement(t, ctx, db, `[]`, `[{"title":"Work","quantity":1,"unit_price":10}]`, "Sent")
	review, err := db.WorkflowPreflight(ctx)
	if err != nil {
		t.Fatal(err)
	}
	mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT jsonb_object_agg(s.id::text,
		CASE w.object_type WHEN 'invoice' THEN 'invoice:void' WHEN 'estimate' THEN 'estimate:estimate'
		ELSE w.object_type||':pending' END) FROM statuses s JOIN status_workflows w ON w.id=s.workflow_id`), &review.Mappings)
	data, err := json.Marshal(review)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "review.json")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FREEFSM_WORKFLOW_MAPPING_FILE", path)
	writer, err := db.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Rollback(context.Background())
	if _, err := writer.Exec(ctx, `LOCK TABLE companies IN ROW EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- db.Migrate(ctx, MigrationFS()) }()
	for {
		var waiting bool
		if err := writer.QueryRow(ctx, `SELECT EXISTS(SELECT FROM pg_locks WHERE relation='companies'::regclass
			AND mode='AccessExclusiveLock' AND NOT granted)`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("migration returned before tenancy lock: %v", err)
		case <-time.After(10 * time.Millisecond):
		}
	}
	if _, err := writer.Exec(ctx, `LOCK TABLE invoices IN ROW EXCLUSIVE MODE NOWAIT`); err != nil {
		t.Fatalf("migration blocked the Companies-first writer: %v", err)
	}
	if _, err := writer.Exec(ctx, `UPDATE invoices SET payments='[{"amount":5,"method":"cash","date":"2020-01-01"}]' WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	if err := writer.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err == nil || !strings.Contains(err.Error(), "invoice:void") {
		t.Fatalf("expected locked review of newly committed Payment: %v", err)
	}
	var intact bool
	mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT jsonb_array_length(payments)=1
		AND NOT EXISTS(SELECT FROM schema_migrations WHERE name='042_normalized_invoice_settlement')
		AND (SELECT company_id IS NULL FROM statuses WHERE id=i.status_id)
		FROM invoices i WHERE i.id=$1`, id), &intact)
	if !intact {
		t.Fatal("failed cutover lost Payment or committed tenancy changes")
	}
}

func TestReviewedVoidSettlementPreflight(t *testing.T) {
	for _, source := range []string{"legacy", "payment", "application"} {
		t.Run(source, func(t *testing.T) {
			db := workflowUpgradeFixture(t, "042_")
			ctx := context.Background()
			id := seedLegacySettlement(t, ctx, db,
				`[{"amount":15,"method":"cash","date":"2020-01-01","reference":"private-reference"}]`,
				`[{"title":"Work","quantity":1,"unit_price":10}]`, "Sent")
			exec := func(sql string, args ...any) {
				t.Helper()
				if _, err := db.Pool.Exec(ctx, sql, args...); err != nil {
					t.Fatal(err)
				}
			}
			exec(`UPDATE statuses SET name='Retired locally' WHERE id=(SELECT status_id FROM invoices WHERE id=$1)`, id)
			receiptInvoice := id
			if source != "legacy" {
				if err := db.Migrate(ctx, settlementMigrationFS(t)); err != nil {
					t.Fatal(err)
				}
			}
			if source == "application" {
				// Only the target maps to Void; the source Payment belongs to
				// another Invoice that retains an eligible manual status.
				mustMigrationScan(t, db.Pool.QueryRow(ctx, `INSERT INTO invoices(company_id,customer_id,status_id,invoice_number,title,line_items,tax_rate)
					SELECT i.company_id,i.customer_id,s.id,2,'Application target',i.line_items,i.tax_rate
					FROM invoices i JOIN statuses old ON old.id=i.status_id
					JOIN statuses s ON s.workflow_id=old.workflow_id AND s.name='Invoiced'
					WHERE i.id=$1 RETURNING id`, receiptInvoice), &id)
				exec(`INSERT INTO credit_applications(id,company_id,customer_id,invoice_id,credit_id,amount_cents,effective_date,actor_id)
					SELECT gen_random_uuid(),c.company_id,c.customer_id,$1,c.id,500,CURRENT_DATE,u.id
					FROM customer_credits c JOIN users u ON u.company_id=c.company_id`, id)
				exec(`SELECT settlement_set_invoice_state($1,'partially_paid')`, id)
			}
			review := func(category string) {
				t.Helper()
				inventory, err := db.WorkflowPreflight(ctx)
				if err != nil {
					t.Fatal(err)
				}
				mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT jsonb_object_agg(s.id::text,
					CASE WHEN s.id=(SELECT status_id FROM invoices WHERE id=$1) THEN $2::text
					WHEN w.object_type='invoice' THEN 'invoice:invoiced'
					WHEN w.object_type='estimate' THEN 'estimate:estimate'
					ELSE w.object_type||':pending' END)
					FROM statuses s JOIN status_workflows w ON w.id=s.workflow_id`, id, category), &inventory.Mappings)
				data, err := json.Marshal(inventory)
				if err != nil {
					t.Fatal(err)
				}
				path := filepath.Join(t.TempDir(), "review.json")
				if err := os.WriteFile(path, data, 0600); err != nil {
					t.Fatal(err)
				}
				t.Setenv("FREEFSM_WORKFLOW_MAPPING_FILE", path)
			}
			review("invoice:void")
			snapshot := func() string {
				t.Helper()
				var state string
				mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT jsonb_build_array(
					(SELECT jsonb_agg(name ORDER BY name) FROM schema_migrations),
					(SELECT to_jsonb(i) FROM invoices i WHERE id=$1))::text`, id), &state)
				return state
			}
			before := snapshot()
			for range 2 {
				err := db.Migrate(ctx, MigrationFS())
				if err == nil || !strings.Contains(err.Error(), "invoice:void") || !strings.Contains(err.Error(), "settlement") ||
					strings.Contains(err.Error(), "private-reference") || strings.Contains(err.Error(), "Retired locally") {
					t.Fatalf("expected actionable, redacted Void settlement refusal, got %v", err)
				}
				if snapshot() != before {
					t.Fatal("blocked review changed Invoice or applied a migration")
				}
			}
			want := "invoice:sent"
			if source == "payment" {
				// The same review becomes safe after actual reversal.
				exec(`INSERT INTO settlement_reversals(id,company_id,operation_type,operation_id,reason,actor_id,effective_date)
					SELECT gen_random_uuid(),p.company_id,'payment',p.id,'Correction',u.id,CURRENT_DATE
					FROM invoice_payments p JOIN users u ON u.company_id=p.company_id WHERE p.invoice_id=$1`, id)
				exec(`SELECT settlement_set_invoice_state($1,'unpaid')`, id)
				want = "invoice:void"
			} else {
				review(want)
			}
			if err := db.Migrate(ctx, MigrationFS()); err != nil {
				t.Fatalf("safe review: %v", err)
			}
			var category string
			var receipts int
			mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT s.category_key,
				(SELECT count(*) FROM invoice_payments WHERE invoice_id=$2 AND amount_cents=1500)
				FROM invoices i JOIN statuses s ON s.id=i.status_id WHERE i.id=$1`, id, receiptInvoice), &category, &receipts)
			if category != want || receipts != 1 {
				t.Fatalf("manual slot=%s, original receipts=%d", category, receipts)
			}
		})
	}
}
