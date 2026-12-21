package database

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

type workflowQuery interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

// Set equivalent of 042's invoice_has_active_settlement. A per-Invoice call
// would repeatedly scan credit_applications on installations without an
// invoice_id index. Unapplied Customer receipts have no Invoice from 092 on.
const activeInvoiceSettlement = `i.id IN (
	SELECT p.invoice_id FROM invoice_payments p WHERE p.invoice_id IS NOT NULL
	AND NOT EXISTS (SELECT FROM settlement_reversals r WHERE r.operation_type='payment' AND r.operation_id=p.id)
	UNION ALL
	SELECT a.invoice_id FROM credit_applications a
	WHERE NOT EXISTS (SELECT FROM settlement_reversals r WHERE r.operation_type='credit_application' AND r.operation_id=a.id)
)`

// Earlier 044 runs could accept Void over active effects. Inspect the stored
// slot even on a fully current installation; never reinterpret the old review.
func checkInstalledVoidSettlement(ctx context.Context, db workflowQuery) error {
	var conflict bool
	if err := db.QueryRow(ctx, `SELECT EXISTS(SELECT FROM invoices i JOIN statuses s ON s.id=i.status_id
		WHERE s.category_key='invoice:void' AND `+activeInvoiceSettlement+`)`).Scan(&conflict); err != nil {
		return fmt.Errorf("installed Invoice settlement preflight unavailable; review the installed workflow schema and read access")
	}
	if conflict {
		return fmt.Errorf("installed invoice:void conflicts with active settlement; review original Invoice status, Payments and Credit applications against verified records before retrying")
	}
	return nil
}
