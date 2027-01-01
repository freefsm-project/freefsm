package database

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// Check the relationships required by 047 before settlement can discard the
// original payment records. Archived and conversion-hidden parents, removed
// Files and inactive uploaders still participate in ownership.
func checkFileOwnership(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}) error {
	var installed bool
	if err := q.QueryRow(ctx, `SELECT to_regclass('files') IS NOT NULL`).Scan(&installed); err != nil {
		return errors.New("File ownership preflight unavailable; check schema access")
	}
	if !installed {
		return nil
	}
	var publication, leases bool
	if err := q.QueryRow(ctx, `SELECT
		EXISTS(SELECT FROM schema_migrations WHERE name='058_file_publication'),
		EXISTS(SELECT FROM schema_migrations WHERE name='108_lease_collaboration')`).Scan(&publication, &leases); err != nil {
		return errors.New("File ownership preflight unavailable; check migration ledger and read access")
	}
	parents := `SELECT 'customer' kind,id,company_id FROM customers
		UNION ALL SELECT 'project',id,company_id FROM projects
		UNION ALL SELECT 'job',id,company_id FROM jobs
		UNION ALL SELECT 'asset',id,company_id FROM assets
		UNION ALL SELECT 'estimate',id,company_id FROM estimates
		UNION ALL SELECT 'invoice',id,company_id FROM invoices`
	if leases {
		parents += ` UNION ALL SELECT 'lease',id,company_id FROM leases`
	}
	// 058 pairs the removal timestamp and actor but has no remover FK.
	// A remover may differ from the uploader and may since have been disabled.
	invalidRemover := "false"
	if publication {
		invalidRemover = `f.removed_by IS NOT NULL AND NOT EXISTS (
			SELECT FROM users r WHERE r.id=f.removed_by AND r.company_id=f.company_id)`
	}

	// Pending 042 fills every null only for a single tenant (creating one
	// when all ownership is absent). With multiple companies it stops before
	// 043. After 042, pending 043 can fill only the File, from the sole
	// company or its typed parent. Customer backfills happen after 047.
	var id int64
	var reason string
	err := q.QueryRow(ctx, `WITH source AS (
		SELECT count(*) n,CASE WHEN count(*)=1 THEN min(id) END sole,
			NOT EXISTS(SELECT FROM schema_migrations WHERE name='042_normalized_invoice_settlement') legacy,
			NOT EXISTS(SELECT FROM schema_migrations WHERE name='043_estimate_invoice_conversion') conversion
		FROM companies
	), projected AS (
		SELECT f.id,u.id uploader,p.id parent,
			`+invalidRemover+` AS invalid_remover,
			s.legacy AND s.n=0 AND f.company_id IS NULL AND u.company_id IS NULL AND p.company_id IS NULL AS new_tenant,
			coalesce(f.company_id,CASE WHEN s.legacy THEN s.sole
				WHEN s.conversion THEN coalesce(s.sole,p.company_id) END) file_company,
			coalesce(u.company_id,CASE WHEN s.legacy THEN s.sole END) uploader_company,
			coalesce(p.company_id,CASE WHEN s.legacy THEN s.sole END) parent_company
		FROM files f CROSS JOIN source s
		LEFT JOIN users u ON u.id=f.uploaded_by
		LEFT JOIN (`+parents+`) p ON p.kind=f.object_type AND p.id=f.object_id
	), findings AS (
		SELECT f.id,CASE
			WHEN uploader IS NULL THEN 'missing uploader'
			WHEN parent IS NULL THEN 'missing or unsupported parent'
			WHEN new_tenant THEN NULL
			WHEN c.id IS NULL THEN 'missing or unresolved File company'
			WHEN uploader_company IS DISTINCT FROM file_company THEN 'missing or mismatched uploader company'
			WHEN parent_company IS DISTINCT FROM file_company THEN 'missing or mismatched parent company'
			WHEN invalid_remover THEN 'missing or cross-company remover'
		END reason FROM projected f LEFT JOIN companies c ON c.id=f.file_company
	) SELECT id,reason FROM findings WHERE reason IS NOT NULL ORDER BY id LIMIT 1`).Scan(&id, &reason)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return errors.New("File ownership preflight unavailable; check installed schema and read access")
	}
	return fmt.Errorf("File ownership preflight: File %d: %s; review uploader, parent and any removal records against verified source evidence before retrying", id, reason)
}
