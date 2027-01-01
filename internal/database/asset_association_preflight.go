package database

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/jackc/pgx/v5"
)

// AssetAssociationReview attests to retaining observed relationships, not to
// reconstructing an unrecorded acquisition, transfer, or service date.
type AssetAssociationReview struct {
	Snapshot                   string          `json:"snapshot"`
	Evidence                   json.RawMessage `json:"evidence"`
	Reviewer                   string          `json:"reviewer"`
	Reason                     string          `json:"reason"`
	AdministratorReviewed      bool            `json:"administrator_reviewed"`
	RetainObservedUnknownDates bool            `json:"retain_observed_unknown_dates"`
	// Computed only from live inventory, never supplied by the reviewer.
	cutoverSnapshot string
}

// 050/051 fill NULL Asset companies from the Customer. 051 also fills NULL
// Customer and Job companies in a single-company installation. Show both the
// observation and expected result; only the locked recheck uses the latter.
const assetAssociationEvidenceSQL = `
WITH sole AS (SELECT min(id) AS id FROM companies HAVING count(*)=1),
observations AS (
 SELECT a.*, coalesce(a.company_id, CASE WHEN $1 THEN coalesce(c.company_id, (SELECT id FROM sole)) END) AS expected_company
 FROM assets a LEFT JOIN customers c ON c.id=a.customer_id
), links AS (
 SELECT j.*, coalesce(j.company_id, CASE WHEN $1 THEN (SELECT id FROM sole) END) AS expected_company
 FROM jobs j WHERE j.asset_id IS NOT NULL
)
SELECT coalesce(jsonb_agg(jsonb_build_object(
 'asset_id',a.id,'customer_id',a.customer_id,'location_id',a.location_id,
 'company_id',CASE WHEN $2 THEN a.expected_company ELSE a.company_id END,
 'cutover_company_id',a.expected_company,
 'effective_date',NULL,'review','Unknown historical dates and ambiguous earlier transitions; preserve observed facts',
 'job_links',coalesce((SELECT jsonb_agg(jsonb_build_object(
   'job_id',j.id,'customer_id',j.customer_id,
   'company_id',CASE WHEN $2 THEN j.expected_company ELSE j.company_id END,
   'cutover_company_id',j.expected_company,
   'cross_customer',j.customer_id IS DISTINCT FROM a.customer_id,'effective_date',NULL
 ) ORDER BY j.id) FROM links j WHERE j.asset_id=a.id),'[]')
) ORDER BY a.id),'[]') FROM observations a`

func associationSnapshot(evidence json.RawMessage) string {
	sum := sha256.Sum256(evidence)
	return hex.EncodeToString(sum[:])
}

func assetAssociationInventory(ctx context.Context, tx pgx.Tx) (AssetAssociationReview, error) {
	out := AssetAssociationReview{Evidence: json.RawMessage(`[]`)}
	var exists, ledger, backfill bool
	if err := tx.QueryRow(ctx, `SELECT to_regclass('assets') IS NOT NULL, to_regclass('schema_migrations') IS NOT NULL`).Scan(&exists, &ledger); err != nil {
		return out, err
	}
	if exists {
		if ledger {
			if err := tx.QueryRow(ctx, `SELECT NOT EXISTS(SELECT FROM schema_migrations WHERE name='051_customer_company_backfill')`).Scan(&backfill); err != nil {
				return out, err
			}
		}
		if err := tx.QueryRow(ctx, assetAssociationEvidenceSQL, backfill, false).Scan(&out.Evidence); err != nil {
			return out, err
		}
	}
	out.Snapshot = associationSnapshot(out.Evidence)
	out.cutoverSnapshot = out.Snapshot
	if backfill && string(out.Evidence) != "[]" {
		var projected json.RawMessage
		if err := tx.QueryRow(ctx, assetAssociationEvidenceSQL, true, true).Scan(&projected); err != nil {
			return out, err
		}
		out.cutoverSnapshot = associationSnapshot(projected)
	}
	return out, nil
}

func (db *DB) AssetAssociationPreflight(ctx context.Context) (AssetAssociationReview, error) {
	tx, err := db.Pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return AssetAssociationReview{}, err
	}
	defer tx.Rollback(ctx)
	return assetAssociationInventory(ctx, tx)
}

func loadAssetAssociationReview(inventory AssetAssociationReview) (AssetAssociationReview, error) {
	if string(inventory.Evidence) == "[]" {
		return inventory, nil
	}
	data, err := os.ReadFile(os.Getenv("FREEFSM_ASSET_ASSOCIATION_REVIEW_FILE"))
	if err != nil {
		return inventory, fmt.Errorf("Asset association cutover requires explicit Administrator review: export AssetAssociationPreflight and supply FREEFSM_ASSET_ASSOCIATION_REVIEW_FILE (snapshot %s); observed facts are unchanged", inventory.Snapshot)
	}
	var review AssetAssociationReview
	if !decodeAssetReview(data, &review, "administrator_reviewed", "retain_observed_unknown_dates") {
		return inventory, fmt.Errorf("invalid Asset association review")
	}
	if review.Snapshot != inventory.Snapshot || !sameWorkflowEvidence(review.Evidence, inventory.Evidence) ||
		!review.AdministratorReviewed || !review.RetainObservedUnknownDates || strings.TrimSpace(review.Reviewer) == "" || strings.TrimSpace(review.Reason) == "" {
		return inventory, fmt.Errorf("Asset association review is stale, incomplete or lacks Administrator approval")
	}
	review.Evidence = inventory.Evidence
	review.cutoverSnapshot = inventory.cutoverSnapshot
	return review, nil
}
