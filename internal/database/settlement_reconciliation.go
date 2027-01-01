package database

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// Only the pending 042 transaction has both the canonical staging inputs and
// a known producer. Never infer a historical producer's evidence from its ledger.
// Calculate excess from cumulative receipts, independently of 042's allocation
// query. SUM(bigint) is numeric: many receipts can exceed bigint in aggregate.
const stagedSettlementFacts = `
WITH receipts AS (
	SELECT invoice_id,ordinal,sum(amount_cents) OVER (
		PARTITION BY invoice_id ORDER BY received_date,ordinal ROWS UNBOUNDED PRECEDING) AS received
	FROM settlement_migration_payments
), split AS (
	SELECT p.*, i.company_id, i.customer_id,
		CASE WHEN p.legacy_id ~* '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$'
			THEN p.legacy_id::uuid ELSE md5(p.invoice_id::text||':'||p.ordinal::text)::uuid END AS id,
		least(p.amount_cents,greatest(r.received-t.total_cents,0)) AS excess
	FROM settlement_migration_payments p
	JOIN receipts r USING (invoice_id,ordinal)
	JOIN settlement_migration_invoice_totals t USING (invoice_id)
	JOIN invoices i ON i.id=p.invoice_id
)
SELECT jsonb_build_array('invoice',i.id,i.company_id,i.customer_id,i.deleted_at,
	CASE WHEN coalesce(p.received,0)>=t.total_cents THEN 'paid'
		WHEN p.received>0 THEN 'partially_paid' ELSE 'unpaid' END) AS fact
FROM invoices i JOIN settlement_migration_invoice_totals t ON t.invoice_id=i.id
LEFT JOIN (SELECT invoice_id,sum(amount_cents) received FROM settlement_migration_payments
	GROUP BY invoice_id) p ON p.invoice_id=i.id
UNION ALL
SELECT jsonb_build_array('payment',id,company_id,customer_id,invoice_id,amount_cents,method,
	received_date,reference,notes,actor_id,created_at,nullif(legacy_id,''),
	source,array_remove(ARRAY[
		CASE WHEN actor_id IS NULL THEN 'actor_unknown' END,
		CASE WHEN created_at IS NULL THEN 'entry_time_unknown' END,
		CASE WHEN legacy_id='' THEN 'receipt_identity_unknown' END
	],NULL),now(),
	CASE WHEN amount_cents>excess THEN jsonb_build_array(invoice_id,amount_cents-excess) END,
	CASE WHEN excess>0 THEN jsonb_build_array(md5('credit:'||id::text)::uuid,
		company_id,customer_id,excess,received_date,now()) END)
FROM split`

// Each child has a unique, non-null payment FK in 042. LEFT JOIN keeps a
// missing child visible and binds the evidence and split to the same receipt.
// No application, refund or reversal can originate in a legacy payment array.
const convertedSettlementFacts = `
SELECT jsonb_build_array('invoice',id,company_id,customer_id,deleted_at,settlement_state) AS fact
FROM invoices
UNION ALL
SELECT jsonb_build_array('payment',p.id,p.company_id,p.customer_id,p.invoice_id,p.amount_cents,p.method,
	p.received_date,p.reference,p.notes,p.actor_id,p.created_at,p.legacy_receipt_id,
	e.source,e.review_issues,e.captured_at,
	CASE WHEN a.payment_id IS NOT NULL THEN jsonb_build_array(a.invoice_id,a.amount_cents) END,
	CASE WHEN c.id IS NOT NULL THEN jsonb_build_array(c.id,c.company_id,c.customer_id,
		c.original_amount_cents,c.source_date,c.created_at) END)
FROM invoice_payments p
LEFT JOIN settlement_legacy_evidence e ON e.payment_id=p.id
LEFT JOIN payment_invoice_allocations a ON a.payment_id=p.id
LEFT JOIN customer_credits c ON c.source_payment_id=p.id
UNION ALL
SELECT jsonb_build_array('unexpected settlement activity')
WHERE EXISTS (SELECT FROM credit_applications) OR EXISTS (SELECT FROM credit_refunds)
	OR EXISTS (SELECT FROM credit_refund_allocations) OR EXISTS (SELECT FROM settlement_reversals)`

type settlementFingerprint [sha256.Size]byte

// 042 drops the inputs. Stream sorted, fixed-width row hashes in one query per
// side; PostgreSQL can spill the sort and Go retains no second copy of the data.
// UNION ALL and concatenation preserve multiplicity, including identical rows.
func fingerprintSettlement(ctx context.Context, tx pgx.Tx, facts string) (settlementFingerprint, error) {
	rows, err := tx.Query(ctx, `SELECT sha256(convert_to(fact::text,'UTF8')) FROM (`+facts+`) facts ORDER BY 1`)
	if err != nil {
		return settlementFingerprint{}, err
	}
	defer rows.Close()
	return readSettlementFingerprint(rows)
}

func readSettlementFingerprint(rows pgx.Rows) (settlementFingerprint, error) {
	h := sha256.New()
	for rows.Next() {
		var digest []byte
		if err := rows.Scan(&digest); err != nil {
			return settlementFingerprint{}, err
		}
		if len(digest) != sha256.Size {
			return settlementFingerprint{}, errors.New("invalid settlement fact digest")
		}
		h.Write(digest)
	}
	if err := rows.Err(); err != nil {
		return settlementFingerprint{}, err
	}
	return settlementFingerprint(h.Sum(nil)), nil
}

func verifyConvertedSettlement(ctx context.Context, tx pgx.Tx, expected settlementFingerprint) error {
	actual, err := fingerprintSettlement(ctx, tx, convertedSettlementFacts)
	if err != nil {
		return fmt.Errorf("read converted facts: %w", err)
	}
	if actual != expected {
		return errors.New("converted invoice state, payments, evidence or credit split differ from staged records")
	}
	return nil
}
