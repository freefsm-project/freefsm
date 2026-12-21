package authorization

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// The compatibility slot selects a candidate only. Use the same current link
// for the Invoice's navigation label and the optional Asset in its PDF.
const invoiceAssetJoin = `LEFT JOIN (job_asset_links link JOIN assets asset ON asset.id=link.asset_id)
 ON link.job_id=j.id AND link.asset_id=j.asset_id AND link.operational AND link.unlinked_at IS NULL
 AND link.customer_id=j.customer_id AND asset.customer_id=j.customer_id AND asset.deleted_at IS NULL
 AND asset.company_id=j.company_id AND j.company_id=d.company_id AND j.customer_id=d.customer_id`

// InvoiceAsset returns only a navigable link, never a historical reference.
func (s *Service) InvoiceAsset(ctx context.Context, a Actor, invoiceID, jobID int64) (*JobAssetReference, error) {
	var out *JobAssetReference
	err := s.WithinActor(ctx, a, func(tx pgx.Tx, p Principal) error {
		if !p.Allows("asset.view", All) {
			return nil
		}
		if _, err := parentAccess(ctx, tx, p, "invoice", invoiceID, "", false); err != nil {
			return err
		}
		if _, err := parentAccess(ctx, tx, p, "job", jobID, "", false); err != nil {
			return err
		}
		var ref JobAssetReference
		err := tx.QueryRow(ctx, `SELECT link.id,link.asset_id,link.number,link.name
 FROM invoices d JOIN jobs j ON j.id=d.job_id `+invoiceAssetJoin+`
 WHERE d.id=$1 AND j.id=$2 AND d.company_id=$3 AND link.id IS NOT NULL`, invoiceID, jobID, p.CompanyID).
			Scan(&ref.ID, &ref.AssetID, &ref.Number, &ref.Name)
		if err == pgx.ErrNoRows {
			return nil
		}
		if err != nil {
			return err
		}
		ref.Operational, ref.CanNavigate = true, true
		out = &ref
		return nil
	})
	return out, err
}
