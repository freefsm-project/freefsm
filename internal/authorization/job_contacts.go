package authorization

import (
	"context"
	"crypto/sha256"
	"fmt"
	"slices"

	"github.com/freefsm-project/freefsm/internal/saveaction"
	"github.com/jackc/pgx/v5"
)

type JobContactChoice struct {
	ID                 int64
	Name               string
	Selected, Archived bool
}

// The Job revision covers membership edits, but a grant or archive change
// can change the checkbox replacement set without changing the Job.
func JobContactReview(choices []JobContactChoice) string {
	if choices == nil {
		return "unavailable"
	}
	var selected []int64
	for _, c := range choices {
		if c.Selected {
			selected = append(selected, c.ID)
		}
	}
	return contactReview(selected)
}

func contactReview(visible []int64) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprint(visible))))
}

// JobContactReference is bounded source-record metadata. An archived target
// exposes only its name/badge, not ordinary detail or an implicit archive grant.
type JobContactReference struct {
	ID       int64
	Name     string
	Archived bool
}

// LinkedJobContacts is an office read, independent of Edit and assignment. The
// assigned field projection remains JobMasters; C grants do not widen here.
func (s *Service) LinkedJobContacts(ctx context.Context, a Actor, id int64) ([]JobContactReference, error) {
	var out []JobContactReference
	err := s.WithinActor(ctx, a, func(tx pgx.Tx, p Principal) error {
		if _, err := parentAccess(ctx, tx, p, "job", id, "", true); err != nil {
			return err
		}
		if !p.Allows("contact.view", All) {
			return nil
		}
		rows, err := tx.Query(ctx, `SELECT c.id,trim(c.first_name||' '||c.last_name),c.deleted_at IS NOT NULL FROM jobs j JOIN job_contacts jc ON jc.job_id=j.id JOIN customer_contacts c ON c.id=jc.contact_id AND c.company_id=j.company_id AND c.customer_id=j.customer_id WHERE j.id=$1 AND j.company_id=$2 ORDER BY c.id`, id, p.CompanyID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var c JobContactReference
			if err := rows.Scan(&c.ID, &c.Name, &c.Archived); err != nil {
				return err
			}
			out = append(out, c)
		}
		return rows.Err()
	})
	return out, err
}

func (s *Service) JobContacts(ctx context.Context, a Actor, id int64) ([]JobContactChoice, error) {
	var choices []JobContactChoice
	err := s.WithinActor(ctx, a, func(tx pgx.Tx, p Principal) error {
		if _, err := parentAccess(ctx, tx, p, "job", id, "", true); err != nil {
			return err
		}
		if !p.Allows("job.relations.edit", All) {
			return ErrForbidden
		}
		if !p.Allows("contact.view", All) {
			return nil
		}
		choices = []JobContactChoice{}
		rows, err := tx.Query(ctx, `SELECT c.id,trim(c.first_name||' '||c.last_name),jc.contact_id IS NOT NULL,c.deleted_at IS NOT NULL FROM jobs j JOIN customer_contacts c ON c.customer_id=j.customer_id AND c.company_id=j.company_id LEFT JOIN job_contacts jc ON jc.job_id=j.id AND jc.contact_id=c.id WHERE j.id=$1 AND (c.deleted_at IS NULL OR ($2 AND jc.contact_id IS NOT NULL)) ORDER BY c.id`, id, p.Allows("contact.archived.view", All))
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var c JobContactChoice
			if err := rows.Scan(&c.ID, &c.Name, &c.Selected, &c.Archived); err != nil {
				return err
			}
			choices = append(choices, c)
		}
		return rows.Err()
	})
	return choices, err
}

// SetJobContacts is a relationship action, independent of planning Edit and
// details requiredness. It never changes Status or derives links from primaries.
func (s *Service) SetJobContacts(ctx context.Context, a Actor, id int64, ids []int64, review string) error {
	ids = slices.Clone(ids)
	slices.Sort(ids)
	ids = slices.Compact(ids)
	return s.WithinActor(ctx, a, func(tx pgx.Tx, p Principal) error {
		if a.Channel == "api" {
			return ErrForbidden
		}
		if _, err := parentAccess(ctx, tx, p, "job", id, "job.relations.edit", true); err != nil {
			return err
		}
		if !p.Allows("contact.view", All) {
			return ErrForbidden
		}
		if err := saveaction.RequireRevision(ctx, tx, p.UserID, fmt.Sprintf("/jobs/%d", id)); err != nil {
			return err
		}
		var customerID int64
		if err := tx.QueryRow(ctx, `SELECT customer_id FROM jobs WHERE id=$1`, id).Scan(&customerID); err != nil {
			return err
		}
		active, err := customerLifecycleState(ctx, tx, p, customerID, true)
		if err != nil {
			return err
		}
		if !active {
			return ErrConflict
		}
		var old, hidden []int64
		if err := tx.QueryRow(ctx, `SELECT coalesce(array_agg(id ORDER BY id),'{}'),
			coalesce(array_agg(id ORDER BY id) FILTER (WHERE archived AND NOT $2),'{}')
			FROM (SELECT c.id,c.deleted_at IS NOT NULL AS archived FROM job_contacts jc
				JOIN customer_contacts c ON c.id=jc.contact_id WHERE jc.job_id=$1 ORDER BY c.id FOR UPDATE OF c) current_contacts`,
			id, p.Allows("contact.archived.view", All)).Scan(&old, &hidden); err != nil {
			return err
		}
		// Only the browser's visible, selected rows are fingerprinted. Direct
		// authorized replacement requests still use the locked current scope.
		var visible []int64
		retained := map[int64]bool{}
		for _, v := range old {
			retained[v] = true
			if _, restricted := slices.BinarySearch(hidden, v); !restricted {
				visible = append(visible, v)
			}
		}
		if review != "" && review != contactReview(visible) {
			return ErrConflict
		}
		for _, v := range ids {
			if _, restricted := slices.BinarySearch(hidden, v); restricted {
				return ErrNotFound
			}
			if retained[v] {
				continue
			}
			var active bool
			err := tx.QueryRow(ctx, `SELECT deleted_at IS NULL FROM customer_contacts WHERE id=$1 AND company_id=$2 AND customer_id=$3 FOR UPDATE`, v, p.CompanyID, customerID).Scan(&active)
			if err == pgx.ErrNoRows {
				return ErrNotFound
			}
			if err != nil {
				return err
			}
			if !active {
				return ErrConflict
			}
		}
		// Only visible memberships participate in checkbox replacement. Never
		// rewrite the scalar to retain it: the mirror would create membership.
		ids = append(ids, hidden...)
		slices.Sort(ids)
		if _, err := tx.Exec(ctx, `UPDATE jobs SET customer_contact_id=NULL WHERE id=$1 AND customer_contact_id=ANY($2::bigint[]) AND NOT(customer_contact_id=ANY($3::bigint[]))`, id, old, ids); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE jobs SET updated_at=clock_timestamp() WHERE id=$1`, id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM job_contacts WHERE job_id=$1 AND NOT(contact_id=ANY($2::bigint[]))`, id, ids); err != nil {
			return err
		}
		for _, v := range ids {
			if retained[v] {
				continue
			}
			if _, err := tx.Exec(ctx, `INSERT INTO job_contacts VALUES($1,$2)`, id, v); err != nil {
				return err
			}
		}
		return audit(ctx, tx, a, p, "job.relations.edit", All, "job", id, map[string]any{"contacts_before": old, "contacts_after": ids})
	})
}
