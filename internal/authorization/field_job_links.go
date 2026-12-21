package authorization

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// FieldJobTargets contains only explicitly selected, current references. The
// scalar selections identify candidates; they never establish membership.
type FieldJobTargets struct {
	AssetID, ContactID     *int64
	Subtasks               []Subtask
	SubtasksReviewRequired bool
}

func (s *Service) FieldJobTargets(ctx context.Context, actor Actor, jobID int64) (FieldJobTargets, error) {
	var links FieldJobTargets
	err := s.WithinActor(ctx, actor, func(tx pgx.Tx, p Principal) error {
		if _, err := parentAccess(ctx, tx, p, "job", jobID, "", false); err != nil {
			return err
		}
		checklist, err := currentChecklist(ctx, tx, jobID)
		if err != nil {
			return err
		}
		links.Subtasks, links.SubtasksReviewRequired = checklist.Entries, checklist.ReviewRequired
		assigned, err := assignedJobAccess(ctx, tx, actor.UserID, jobID, false)
		if err != nil {
			return err
		}
		visible := func(permission string) bool {
			return p.Allows(permission, All) || assigned && p.Allows(permission, Context)
		}
		return tx.QueryRow(ctx, `
			SELECT a.id, c.id
			FROM jobs j
			LEFT JOIN job_asset_links l ON $3 AND l.job_id=j.id AND l.asset_id=j.asset_id
				AND l.customer_id=j.customer_id AND l.operational AND l.unlinked_at IS NULL
			LEFT JOIN assets a ON a.id=l.asset_id AND a.company_id=j.company_id
				AND a.customer_id=j.customer_id AND a.deleted_at IS NULL
			LEFT JOIN job_contacts jc ON $4 AND jc.job_id=j.id AND jc.contact_id=j.customer_contact_id
			LEFT JOIN customer_contacts c ON c.id=jc.contact_id AND c.company_id=j.company_id
				AND c.customer_id=j.customer_id AND c.deleted_at IS NULL
			WHERE j.id=$1 AND j.company_id=$2`, jobID, p.CompanyID, visible("asset.view"), visible("contact.view")).Scan(&links.AssetID, &links.ContactID)
	})
	return links, err
}
