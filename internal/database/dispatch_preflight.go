package database

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"time"

	"github.com/freefsm-project/freefsm/internal/protectedaudit"
	"github.com/jackc/pgx/v5"
)

// Use the original authority mutex and input DDL for both staging and retry.
// Hold the evidence stable through 076's own source and plan checks and rewrite.
func lockDispatchInput(ctx context.Context, tx pgx.Tx) error {
	sql, err := fs.ReadFile(MigrationFS(), "076_job_dispatch.up.sql")
	if err != nil {
		return err
	}
	ddl, _, ok := strings.Cut(string(sql), "CREATE FUNCTION job_dispatch_source")
	if !ok {
		return errors.New("missing dispatch approval DDL boundary")
	}
	_, err = tx.Exec(ctx, ddl+`
		LOCK TABLE authorization_state, jobs, job_assignments, job_dispatch_legacy_approvals
		IN SHARE ROW EXCLUSIVE MODE`)
	return err
}

// Bind the stored JSONB and exact review instant without copying Job data into
// the audit log. Epoch seconds are independent of the connection's timezone.
const dispatchDigest = `encode(sha256(convert_to(jsonb_build_array(
	a.job_id,a.source,a.plan,a.reviewer_id,extract(epoch FROM a.reviewed_at),a.reason
)::text,'UTF8')),'hex')`

// Both the source and plan go through jsonb, which silently drops duplicate
// keys. Use the review token walk without workflow envelope case folding.
func validDispatchJSON(raw json.RawMessage) bool {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	return json.Valid(raw) && checkWorkflowReviewKeys(d, false) == nil
}

func validateDispatchPlan(plan json.RawMessage) error {
	var fields map[string]json.RawMessage
	if !validDispatchJSON(plan) || json.Unmarshal(plan, &fields) != nil || len(fields) != 6 {
		return errors.New("dispatch plan must contain exactly the six documented fields")
	}
	instants := make(map[string]time.Time, 4)
	for _, key := range []string{"start", "end", "arrival_start", "arrival_end", "due_date"} {
		if string(fields[key]) == "null" {
			continue
		}
		var value string
		if json.Unmarshal(fields[key], &value) != nil {
			return errors.New("dispatch plan requires explicit string or null schedule fields")
		}
		if key == "due_date" {
			if _, ok := parsePostgresDate(value); !ok {
				return errors.New("dispatch plan requires a valid YYYY-MM-DD due date")
			}
			continue
		}
		instant, ok := parsePostgresInstant(value)
		if !ok {
			return errors.New("dispatch plan requires RFC3339 instants with Z or offsets within ±15:59 and microsecond precision")
		}
		instants[key] = instant
	}
	// Match 076's timestamptz comparisons, including both arrival boundaries.
	start, hasStart := instants["start"]
	end, hasEnd := instants["end"]
	if hasStart != hasEnd || (hasStart && !start.Before(end)) {
		return errors.New("dispatch plan requires both start and end with start before end, or neither")
	}
	open, hasOpen := instants["arrival_start"]
	closeAt, hasClose := instants["arrival_end"]
	if hasOpen != hasClose || (hasOpen && (!hasStart || open.After(start) || closeAt.Before(start))) {
		return errors.New("dispatch plan requires both arrival bounds containing the scheduled start, or neither")
	}
	var ids []int64
	if json.Unmarshal(fields["assignee_ids"], &ids) != nil || ids == nil {
		return errors.New("dispatch plan requires an array of integer assignee IDs")
	}
	seen := make(map[int64]bool, len(ids))
	for _, id := range ids {
		if id <= 0 || seen[id] {
			return errors.New("dispatch plan requires distinct positive assignee IDs")
		}
		seen[id] = true
	}
	return nil
}

// RecordDispatchApproval stages one authenticated maintenance decision. The
// caller authenticates the reviewer and owns commit/rollback of this transaction.
func RecordDispatchApproval(ctx context.Context, tx pgx.Tx, reviewerID, jobID int64, source, plan json.RawMessage, reason string) error {
	if strings.TrimSpace(reason) == "" || !validDispatchJSON(source) {
		return errors.New("dispatch approval requires source, plan and reason")
	}
	if err := validateDispatchPlan(plan); err != nil {
		return err
	}
	if err := lockDispatchInput(ctx, tx); err != nil {
		return err
	}
	var roleID int64
	err := tx.QueryRow(ctx, `SELECT r.id FROM jobs j
		JOIN users u ON u.company_id=j.company_id
		JOIN authorization_roles r ON r.id=u.authorization_role_id
		WHERE j.id=$1 AND u.id=$2 AND u.is_active AND NOT u.force_password_change AND r.protected
		AND (SELECT ready FROM authorization_state)
		AND NOT EXISTS (SELECT FROM schema_migrations WHERE name='076_job_dispatch')
		AND $3::jsonb=jsonb_build_object('job',to_jsonb(j),'assignments',coalesce(
			(SELECT jsonb_agg(to_jsonb(ja) ORDER BY ja.id) FROM job_assignments ja WHERE ja.job_id=j.id),'[]'))`, jobID, reviewerID, source).Scan(&roleID)
	if errors.Is(err, pgx.ErrNoRows) {
		return errors.New("Job dispatch requires Administrator review: approval is stale, incomplete or lacks current protected Administrator identity")
	}
	if err != nil {
		return err
	}
	var digest string
	err = tx.QueryRow(ctx, `INSERT INTO job_dispatch_legacy_approvals AS a
		(job_id,source,plan,reviewer_id,reviewed_at,reason) VALUES($1,$2,$3,$4,clock_timestamp(),$5)
		ON CONFLICT(job_id) DO UPDATE SET source=excluded.source,plan=excluded.plan,
		reviewer_id=excluded.reviewer_id,reviewed_at=excluded.reviewed_at,reason=excluded.reason
		RETURNING `+dispatchDigest, jobID, source, plan, reviewerID, reason).Scan(&digest)
	if err != nil {
		return err
	}
	return protectedaudit.RecordProduct(ctx, tx, protectedaudit.ProductAction{
		ActorID: reviewerID, RoleID: roleID, Action: "cutover.dispatch.approve", Scope: "S",
		TargetType: "job", TargetID: jobID, Channel: "maintenance",
		Detail: map[string]string{"approval_sha256": digest},
	})
}

func preflightDispatch(ctx context.Context, tx pgx.Tx) error {
	if err := lockDispatchInput(ctx, tx); err != nil {
		return err
	}
	// Previously staged decisions also need to be lossless before 076 casts
	// the reviewed strings to timestamps.
	rows, err := tx.Query(ctx, `SELECT job_id,plan FROM job_dispatch_legacy_approvals ORDER BY job_id`)
	if err != nil {
		return err
	}
	var plan json.RawMessage
	var jobID int64
	if _, err := pgx.ForEachRow(rows, []any{&jobID, &plan}, func() error {
		if err := validateDispatchPlan(plan); err != nil {
			return fmt.Errorf("Job dispatch requires Administrator review for Job %d: %w", jobID, err)
		}
		return nil
	}); err != nil {
		return err
	}
	// Only the latest decision for each Job can be used. The original SQL
	// independently validates every approval against the live source and Role.
	_, err = tx.Exec(ctx, `DO $$ DECLARE missing text; BEGIN
		IF EXISTS (SELECT FROM job_dispatch_legacy_approvals a
			LEFT JOIN users u ON u.id=a.reviewer_id
			LEFT JOIN LATERAL (SELECT actor_id,role_id,detail FROM authorization_audit
				WHERE actor_kind='product-user' AND action='cutover.dispatch.approve'
				AND scope='S' AND channel='maintenance' AND outcome='success'
				AND target_type='job' AND target_id=a.job_id ORDER BY id DESC LIMIT 1) audit ON true
			WHERE (SELECT ready FROM authorization_state) IS NOT TRUE
			OR audit.actor_id IS DISTINCT FROM a.reviewer_id OR audit.role_id IS DISTINCT FROM u.authorization_role_id
			OR audit.detail->>'approval_sha256' IS DISTINCT FROM `+dispatchDigest+`) THEN
			RAISE EXCEPTION 'Job dispatch requires Administrator review: approval is stale, incomplete or lacks current protected Administrator identity or matching audit';
		END IF;

		-- 076 removes known object keys during inventory. Reject malformed
		-- entries even with an approval, before that operation can throw.
		SELECT string_agg(j.id::text,', ' ORDER BY j.id) INTO missing
		FROM jobs j WHERE EXISTS (SELECT FROM jsonb_array_elements(
			CASE WHEN jsonb_typeof(j.assignments)='array' THEN j.assignments ELSE '[]' END) e
			WHERE jsonb_typeof(e)<>'object');
		IF missing IS NOT NULL THEN
			RAISE EXCEPTION 'Job dispatch requires Administrator review for Jobs %: malformed legacy assignment entries must be objects. Preserve and review source records; nothing was changed.',missing;
		END IF;

		-- Each entry must match a distinct relationship, and the counts must
		-- agree. This also catches a duplicate substituted for a missing ID.
		-- A conflicting form hint warrants review but cannot require membership.
		SELECT string_agg(j.id::text,', ' ORDER BY j.id) INTO missing
		FROM jobs j WHERE NOT EXISTS (SELECT FROM job_dispatch_legacy_approvals a WHERE a.job_id=j.id)
		AND (jsonb_typeof(j.assignments) IS DISTINCT FROM 'array' OR EXISTS (
			SELECT FROM jsonb_array_elements(CASE WHEN jsonb_typeof(j.assignments)='array'
				THEN j.assignments ELSE '[]' END) e
			LEFT JOIN job_assignments ja ON ja.job_id=j.id AND ja.user_id::text=e->>'user_id'
			LEFT JOIN users u ON u.id=ja.user_id AND u.company_id=j.company_id
			HAVING count(*)<>count(DISTINCT u.id)
			OR count(*)<>(SELECT count(*) FROM job_assignments ja WHERE ja.job_id=j.id)
			OR bool_or((e ? 'name' AND e->'name' IS DISTINCT FROM to_jsonb(u.name))
				OR (e ? 'preserved_user_id' AND e->>'preserved_user_id' IS DISTINCT FROM u.id::text))
		));
		IF missing IS NOT NULL THEN
			RAISE EXCEPTION 'Job dispatch requires Administrator review for Jobs %: legacy assignment mapping requires review. Preserve and explicitly map source records using docs/job-dispatch.md; nothing was changed.',missing;
		END IF;
	END $$`)
	return err
}
