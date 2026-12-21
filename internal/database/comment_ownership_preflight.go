package database

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

func lockAndCheckCommentOwnership(ctx context.Context, tx pgx.Tx) error {
	// 043 and 058 can each start after an earlier ownership check committed.
	// Lock in 042 order, then read a fresh snapshot after pending writers finish.
	if _, err := tx.Exec(ctx, `LOCK TABLE companies,assets,comments,customers,estimates,invoices,jobs,projects,users
		IN ACCESS EXCLUSIVE MODE`); err != nil {
		return fmt.Errorf("Comment ownership preflight: lock ownership source: %w", err)
	}
	return checkCommentOwnership(ctx, tx)
}

// Comment authors have been User IDs since 016, without a foreign key.
// Disabled accounts and removed Comments remain historical evidence.
func checkCommentOwnership(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}) error {
	var installed bool
	if err := q.QueryRow(ctx, `SELECT to_regclass('comments') IS NOT NULL`).Scan(&installed); err != nil {
		return err
	}
	if !installed {
		return nil
	}
	var tenancy, assets, threads, leases bool
	if err := q.QueryRow(ctx, `SELECT
		EXISTS(SELECT FROM schema_migrations WHERE name='021_company_id_multitenant'),
		EXISTS(SELECT FROM schema_migrations WHERE name='024_assets'),
		EXISTS(SELECT FROM schema_migrations WHERE name='058_comment_threads'),
		EXISTS(SELECT FROM schema_migrations WHERE name='105_draft_lease_registration')`).Scan(&tenancy, &assets, &threads, &leases); err != nil {
		return errors.New("Comment ownership preflight unavailable; check migration ledger and read access")
	}
	// Match the exact typed parent, including archived and conversion-hidden rows.
	column, companyCheck, companySource := "", "", ""
	child := ""
	if tenancy {
		column = ",company_id,company_id AS recorded_company"
		// Only pending deterministic backfills can supply missing companies:
		// 042 materializes single-tenant installations, 043 follows typed
		// parents, 050/051 follow Customer ownership or the sole company.
		companySource = `CROSS JOIN (SELECT count(*) n,
			NOT EXISTS(SELECT FROM schema_migrations WHERE name='042_normalized_invoice_settlement') legacy,
			NOT EXISTS(SELECT FROM schema_migrations WHERE name='043_estimate_invoice_conversion') relations,
			NOT EXISTS(SELECT FROM schema_migrations WHERE name='051_customer_company_backfill') masters
			FROM companies) s
			LEFT JOIN companies owner ON owner.id=coalesce(c.company_id,u.company_id,p.company_id)`
		child = `,coalesce(x.company_id,CASE WHEN NOT EXISTS(
			SELECT FROM schema_migrations WHERE name='051_customer_company_backfill')
			THEN (SELECT company_id FROM customers WHERE id=x.customer_id) END),x.company_id`
		// 043 needs the company as recorded at that step, not the projected
		// result of 050/051. It always compares both document parent types.
		companyCheck = `WHEN s.legacy AND s.n>1 AND p.recorded_company IS NULL THEN 'unresolved parent company before 042'
			WHEN s.relations AND NOT s.legacy AND p.recorded_company IS NULL
				AND (p.kind IN ('estimate','invoice') OR (s.n<>1 AND c.company_id IS NULL))
				THEN 'unresolved parent company before 043'
			WHEN u.company_id <> p.company_id OR c.company_id <> p.company_id
			OR c.company_id <> u.company_id THEN 'company mismatch'
			WHEN s.legacy AND s.n<=1 AND coalesce(c.company_id,u.company_id,p.company_id) IS NULL THEN NULL
			WHEN owner.id IS NULL THEN 'missing company'
			WHEN u.company_id IS NULL AND NOT (s.legacy AND s.n=1) THEN 'unresolved author company'
			WHEN p.company_id IS NULL AND NOT (s.masters AND s.n=1) THEN 'unresolved parent company'
			WHEN c.company_id IS NULL AND (NOT s.relations OR (s.legacy AND s.n>1)) THEN 'unresolved Comment company'`
	}
	parents := `SELECT 'customer' kind,id` + column + ` FROM customers
		UNION ALL SELECT 'project',id` + child + ` FROM projects x
		UNION ALL SELECT 'job',id` + column + ` FROM jobs
		UNION ALL SELECT 'estimate',id` + column + ` FROM estimates
		UNION ALL SELECT 'invoice',id` + column + ` FROM invoices`
	if assets {
		parents += ` UNION ALL SELECT 'asset',id` + child + ` FROM assets x`
	}
	if leases {
		parents += ` UNION ALL SELECT 'lease',id,company_id,company_id FROM leases`
	}
	threadCheck := ""
	if threads {
		threadCheck = `WHEN c.removed_by IS NOT NULL AND NOT EXISTS (
			SELECT FROM users remover WHERE remover.id=c.removed_by AND remover.company_id=c.company_id
		) THEN 'missing or cross-company remover'
		WHEN c.reply_to IS NOT NULL AND NOT EXISTS (
			SELECT FROM comments root WHERE root.id=c.reply_to AND root.reply_to IS NULL
			AND root.company_id=c.company_id AND root.object_type=c.object_type AND root.object_id=c.object_id
		) THEN 'invalid reply parent'`
	}
	var id int64
	var reason string
	err := q.QueryRow(ctx, `SELECT id,reason FROM (
		SELECT c.id,CASE WHEN u.id IS NULL THEN 'missing author'
			WHEN p.id IS NULL THEN 'missing or unsupported parent' `+threadCheck+companyCheck+` END reason
		FROM comments c LEFT JOIN users u ON u.id=c.author_id
		LEFT JOIN (`+parents+`) p ON p.kind=c.object_type AND p.id=c.object_id `+companySource+`
		) facts WHERE reason IS NOT NULL ORDER BY id LIMIT 1`).Scan(&id, &reason)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return errors.New("Comment ownership preflight unavailable; check installed schema and read access")
	}
	return fmt.Errorf("Comment ownership preflight: Comment %d: %s; review original User and parent records against verified source evidence before retrying", id, reason)
}
