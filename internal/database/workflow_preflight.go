package database

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
)

// WorkflowPreflight inventories raw definitions and every record, without
// filtering archive/conversion visibility or guessing a meaning from a label.
type WorkflowPreflight struct {
	Snapshot string            `json:"snapshot"`
	Evidence json.RawMessage   `json:"evidence"`
	Mappings map[string]string `json:"mappings"`
	// Captured by the runner, never supplied by the review file.
	applied []string
}

func workflowInventory(ctx context.Context, tx workflowQuery) (WorkflowPreflight, error) {
	var out WorkflowPreflight
	// Archive/conversion columns may not exist yet on legacy installations.
	// Row JSON yields null for absent columns and preserves their values when
	// present, without changing the schema or omitting any referenced records.
	err := tx.QueryRow(ctx, `SELECT jsonb_build_object(
	 'statuses',coalesce((SELECT jsonb_agg(to_jsonb(s) ORDER BY s.id) FROM statuses s),'[]'),
	 'workflows',coalesce((SELECT jsonb_agg(to_jsonb(w) ORDER BY w.id) FROM status_workflows w),'[]'),
	 'references',coalesce((SELECT jsonb_agg(r ORDER BY r->>'type',r->>'id') FROM (
	 SELECT jsonb_build_object('type','job','id',id,'status_id',status_id,'archived_at',to_jsonb(jobs)->'deleted_at') r FROM jobs
	 UNION ALL SELECT jsonb_build_object('type','project','id',id,'status_id',status_id,'archived_at',to_jsonb(projects)->'deleted_at') FROM projects
	 UNION ALL SELECT jsonb_build_object('type','estimate','id',id,'status_id',status_id,'archived_at',to_jsonb(estimates)->'deleted_at','hidden_at',to_jsonb(estimates)->'conversion_hidden_at') FROM estimates
	 UNION ALL SELECT jsonb_build_object('type','invoice','id',id,'status_id',status_id,'archived_at',to_jsonb(invoices)->'deleted_at','hidden_at',to_jsonb(invoices)->'conversion_hidden_at') FROM invoices) refs),'[]')),
	 ARRAY(SELECT name FROM schema_migrations)`).Scan(&out.Evidence, &out.applied)
	if err != nil {
		return out, err
	}
	hash := sha256.Sum256(out.Evidence)
	out.Snapshot = hex.EncodeToString(hash[:])
	out.Mappings = map[string]string{}
	return out, nil
}

// Only the effects of migrations pending at inventory time may differ from
// the reviewed source. References never change during a reviewed upgrade.
// Compare JSONB in PostgreSQL to retain exact IDs, timestamps and nulls.
func verifyLockedWorkflow(ctx context.Context, tx pgx.Tx, review, current WorkflowPreflight) error {
	ran := func(name string) bool {
		return !slices.Contains(review.applied, name) && slices.Contains(current.applied, name)
	}
	// At the 042 checkpoint tenancy is already materialized in this transaction,
	// but the migration ledger entry won't exist until after settlement succeeds.
	tenancy := !slices.Contains(review.applied, "042_normalized_invoice_settlement")
	var matches bool
	err := tx.QueryRow(ctx, `
		WITH source AS (SELECT $1::jsonb original, $2::jsonb actual),
		owner AS (SELECT CASE WHEN $3 AND count(*)=1 THEN min(id) END id FROM companies),
		workflows(w) AS (
			SELECT w FROM source, jsonb_array_elements(original->'workflows') AS definitions(w)
			UNION ALL
			-- 013 creates a single empty workflow under the review marker.
			SELECT jsonb_build_object('id',w.id,'name','Default Project Workflow',
				'object_type','project','created_at',m.applied_at)
			FROM status_workflows w JOIN schema_migrations m ON m.name='013_project_workflow'
			WHERE $4 AND w.object_type='project' AND w.created_at=m.applied_at
		), expected AS (
			SELECT s || CASE WHEN owner.id IS NOT NULL AND s->>'company_id' IS NULL
				THEN jsonb_build_object('company_id',owner.id) ELSE '{}'::jsonb END
			|| CASE WHEN $5 AND w->>'object_type'='invoice' THEN jsonb_build_object('sort_order',
				coalesce(array_position(ARRAY['Draft','Invoiced','Sent','Partially Paid','Paid','Void'],s->>'name'),
					(s->>'sort_order')::int)) ELSE '{}'::jsonb END
			|| CASE WHEN $6 THEN jsonb_build_object(
				'document_role',CASE WHEN w->>'object_type' IN ('estimate','invoice') AND lower(s->>'name')='draft'
					THEN 'draft' ELSE 'standard' END,
				'estimate_convertible',w->>'object_type'='estimate' AND lower(s->>'name') IN ('accepted','approved'))
				ELSE '{}'::jsonb END status
			FROM source, owner, jsonb_array_elements(original->'statuses') AS definitions(s)
			JOIN workflows ON w->'id'=s->'workflow_id'
		)
		SELECT original->'references'=actual->'references'
			AND (NOT $4 OR (SELECT count(*) FROM workflows WHERE w->>'object_type'='project')=1)
			AND actual->'workflows'=(SELECT jsonb_agg(w || CASE WHEN owner.id IS NOT NULL AND w->>'company_id' IS NULL
				THEN jsonb_build_object('company_id',owner.id) ELSE '{}'::jsonb END ORDER BY w->'id') FROM workflows,owner)
			AND actual->'statuses'=(SELECT jsonb_agg(status ORDER BY status->'id') FROM expected)
		FROM source`, review.Evidence, current.Evidence, tenancy, ran("013_project_workflow"),
		ran("032_invoice_invoiced_status"), ran("043_estimate_invoice_conversion")).Scan(&matches)
	if err != nil {
		return fmt.Errorf("verify locked workflow review: %w", err)
	}
	if !matches {
		return fmt.Errorf("workflow review is stale; export WorkflowPreflight and review the current definitions and references")
	}
	return nil
}

func (db *DB) WorkflowPreflight(ctx context.Context) (WorkflowPreflight, error) {
	tx, err := db.Pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return WorkflowPreflight{}, err
	}
	defer tx.Rollback(ctx)
	return workflowInventory(ctx, tx)
}

// Check the prerequisites of pending workflow migrations before any earlier
// checkpoint can commit. The migrations still enforce them under lock.
func reviewInstalledWorkflow(ctx context.Context, db workflowQuery, inventory WorkflowPreflight, files []string) (*WorkflowPreflight, error) {
	pending := func(name string) bool {
		return slices.Contains(files, name+".up.sql") && !slices.Contains(inventory.applied, name)
	}
	var count int
	var duplicates, invalidDraft, blanks bool
	// 043 matches Draft without trimming. Its LEFT JOIN also rejects a
	// document workflow with no definitions at all.
	err := db.QueryRow(ctx, `SELECT count(*),
		count(*) > count(DISTINCT (workflow_id, lower(btrim(name)))),
		$1::boolean AND EXISTS (
			SELECT FROM status_workflows w LEFT JOIN statuses s
				ON s.workflow_id=w.id AND lower(s.name)='draft'
			WHERE w.object_type IN ('estimate','invoice')
			GROUP BY w.id HAVING count(s.id)<>1
		), count(*) FILTER (WHERE btrim(name)='')>0
		FROM statuses`, pending("043_estimate_invoice_conversion")).Scan(&count, &duplicates, &invalidDraft, &blanks)
	if err != nil {
		return nil, fmt.Errorf("check workflow labels: %w", err)
	}
	if duplicates {
		return nil, fmt.Errorf("workflow preflight: duplicate case-insensitive labels exist within a workflow; resolve the conflicting labels and export a new workflow review")
	}
	if invalidDraft {
		return nil, fmt.Errorf("workflow preflight: migration 043 requires every Estimate and Invoice workflow to contain exactly one status named Draft; resolve the labels and export a new workflow review")
	}
	if count == 0 {
		// There is no mapping to review, but a legacy record can still
		// contain a dangling reference. The count was read after inventory.
		statusTypes, err := inventory.validatedStatusTypes()
		if err != nil {
			return nil, err
		}
		if len(statusTypes) != 0 {
			return nil, fmt.Errorf("workflow review is stale; repeat WorkflowPreflight before migration")
		}
		return nil, nil
	}
	review, err := loadWorkflowReview(inventory, count)
	if err != nil {
		return nil, err
	}
	if blanks {
		if err := checkRetainedWorkflowLabels(ctx, db, review, pending("032_invoice_invoiced_status")); err != nil {
			return nil, err
		}
	}
	if err := checkReviewedVoidSettlement(ctx, db, review); err != nil {
		return nil, err
	}
	return &review, nil
}

// 044 checks for blank names after consolidating Invoice slots. Only reviewed
// mappings define those slots. Labels break ties within a slot, and a pending
// 032 rewrites the order of certain exact Invoice names before 044 ranks them.
func checkRetainedWorkflowLabels(ctx context.Context, db workflowQuery, review WorkflowPreflight, reorder bool) error {
	var blank bool
	err := db.QueryRow(ctx, `WITH definitions AS (
		SELECT s.id,s.workflow_id,s.name,w.object_type,$1::jsonb->>s.id::text AS category,
			CASE WHEN $2 AND w.object_type='invoice' THEN coalesce(
				array_position(ARRAY['Draft','Invoiced','Sent','Partially Paid','Paid','Void'],s.name),
				s.sort_order) ELSE s.sort_order END AS effective_order
		FROM statuses s JOIN status_workflows w ON w.id=s.workflow_id
	), ranked AS (
		SELECT *,row_number() OVER (PARTITION BY workflow_id,category ORDER BY
			(lower(btrim(name))=lower(replace(split_part(category,':',2),'_',' '))) DESC,
			effective_order,id) AS priority
		FROM definitions
	)
	SELECT EXISTS (SELECT FROM ranked WHERE btrim(name)='' AND (object_type<>'invoice' OR priority=1))`,
		review.Mappings, reorder).Scan(&blank)
	if err != nil {
		return fmt.Errorf("check retained workflow labels: %w", err)
	}
	if blank {
		return fmt.Errorf("workflow preflight: migration 044 would retain a blank status label; resolve the label and export a new workflow review")
	}
	return nil
}

// The reviewed manual slot, not the old label or the projected balance, must
// be compatible with every Invoice, including archived and hidden references.
// Check before any checkpoint and again under the 042/044 cutover locks.
func checkReviewedVoidSettlement(ctx context.Context, db workflowQuery, review WorkflowPreflight) error {
	tx, inTransaction := db.(pgx.Tx)
	if !inTransaction {
		// Reading the operator's file may take time. No migration has run yet,
		// so require the exact original snapshot before using the mappings.
		current, err := workflowInventory(ctx, db)
		if err != nil {
			return err
		}
		if current.Snapshot != review.Snapshot {
			return fmt.Errorf("workflow review is stale; repeat WorkflowPreflight before migration")
		}
	}
	var normalized bool
	if err := db.QueryRow(ctx, `SELECT EXISTS(SELECT FROM schema_migrations WHERE name='042_normalized_invoice_settlement')`).Scan(&normalized); err != nil {
		return err
	}
	effects := `i.payments IS DISTINCT FROM '[]'::jsonb`
	if normalized {
		effects = activeInvoiceSettlement
	} else if inTransaction {
		current, err := workflowInventory(ctx, tx)
		if err != nil {
			return err
		}
		if err := verifyLockedWorkflow(ctx, tx, review, current); err != nil {
			return err
		}
	}
	var conflict bool
	if err := db.QueryRow(ctx, `SELECT EXISTS(SELECT FROM invoices i
		WHERE ($1::jsonb ->> i.status_id::text)='invoice:void' AND `+effects+`)`, review.Mappings).Scan(&conflict); err != nil {
		return fmt.Errorf("check reviewed Invoice settlement: %w", err)
	}
	if conflict {
		return fmt.Errorf("workflow preflight: invoice:void conflicts with active settlement; reconcile the recorded payments or Credit applications and review the manual Invoice mapping before retrying")
	}
	return nil
}

func preflightWorkflow(ctx context.Context, tx pgx.Tx, fresh bool, reviewed *WorkflowPreflight) error {
	if _, err := tx.Exec(ctx, `LOCK TABLE statuses,status_workflows,jobs,projects,estimates,invoices IN ACCESS EXCLUSIVE MODE`); err != nil {
		return err
	}
	var count int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM statuses`).Scan(&count); err != nil {
		return err
	}
	if fresh && count == 0 {
		return nil
	}
	inventory, err := workflowInventory(ctx, tx)
	if err != nil {
		return err
	}
	if count == 0 && reviewed == nil {
		// Recheck even when no review file was required before the locks.
		_, err := inventory.validatedStatusTypes()
		return err
	}
	if fresh {
		// These are this binary's newly inserted seed rows, never installed data.
		_, err = tx.Exec(ctx, `SELECT set_config('freefsm.workflow_review',coalesce((SELECT jsonb_object_agg(s.id::text,w.object_type||':'||CASE lower(s.name) WHEN 'scheduled' THEN 'pending' WHEN 'on hold' THEN 'pending' WHEN 'opportunity' THEN 'new' WHEN 'planning' THEN 'in_progress' WHEN 'declined' THEN 'rejected' WHEN 'paid' THEN 'sent' WHEN 'partially paid' THEN 'sent' ELSE replace(lower(s.name),' ','_') END)::text FROM statuses s JOIN status_workflows w ON w.id=s.workflow_id),'{}'),true)`)
		return err
	}
	var review WorkflowPreflight
	if reviewed != nil {
		if err := verifyLockedWorkflow(ctx, tx, *reviewed, inventory); err != nil {
			return err
		}
		review = *reviewed
	} else {
		var err error
		review, err = loadWorkflowReview(inventory, count)
		if err != nil {
			return err
		}
	}
	if err := checkReviewedVoidSettlement(ctx, tx, review); err != nil {
		return err
	}
	encoded, err := json.Marshal(review.Mappings)
	if err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `SELECT set_config('freefsm.workflow_review',$1,true)`, string(encoded)); err != nil {
		return err
	}
	// Preserve pre-upgrade evidence, including identities an earlier legacy
	// settlement migration may consolidate. No transition history is invented.
	if _, err = tx.Exec(ctx, `CREATE TABLE workflow_migration_evidence(snapshot text PRIMARY KEY,evidence jsonb NOT NULL,mappings jsonb NOT NULL,reviewed_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO workflow_migration_evidence(snapshot,evidence,mappings) VALUES($1,$2,$3)`, review.Snapshot, review.Evidence, encoded)
	return err
}

// Accept reformatting by the JSON editor without rounding bigint identities.
func sameWorkflowEvidence(a, b json.RawMessage) bool {
	var left, right any
	decode := func(raw json.RawMessage, dest *any) error {
		d := json.NewDecoder(bytes.NewReader(raw))
		d.UseNumber()
		return d.Decode(dest)
	}
	return decode(a, &left) == nil && decode(b, &right) == nil && reflect.DeepEqual(left, right)
}

// Walk the original tokens before decoding into maps or structs, which would
// silently merge or overwrite repeated decisions. Token unescapes member names.
func checkWorkflowReviewKeys(d *json.Decoder, root bool) error {
	token, err := d.Token()
	if err != nil {
		return err
	}
	switch token {
	case json.Delim('{'):
		seen := make(map[string]bool)
		for d.More() {
			member, err := d.Token()
			if err != nil {
				return err
			}
			key, ok := member.(string)
			if !ok {
				return fmt.Errorf("expected workflow review field")
			}
			if root {
				// Only the envelope is decoded into a struct. Match its
				// case-insensitive field lookup without folding evidence keys.
				for _, field := range []string{"snapshot", "evidence", "mappings"} {
					if strings.EqualFold(key, field) {
						key = field
						break
					}
				}
			}
			if seen[key] {
				return fmt.Errorf("duplicate JSON field in workflow review")
			}
			seen[key] = true
			if err := checkWorkflowReviewKeys(d, false); err != nil {
				return err
			}
		}
	case json.Delim('['):
		for d.More() {
			if err := checkWorkflowReviewKeys(d, false); err != nil {
				return err
			}
		}
	default:
		return nil
	}
	_, err = d.Token()
	return err
}

// Resolve references against the original definitions, before 044 can delete
// consolidated Invoice statuses and null out a different object's legacy FK.
// Keep export available even when the installation needs repair.
func (inventory WorkflowPreflight) validatedStatusTypes() (map[int64]string, error) {
	var evidence struct {
		Statuses []struct {
			ID         int64 `json:"id"`
			WorkflowID int64 `json:"workflow_id"`
		} `json:"statuses"`
		Workflows []struct {
			ID   int64  `json:"id"`
			Type string `json:"object_type"`
		} `json:"workflows"`
		References []struct {
			Type     string `json:"type"`
			ID       int64  `json:"id"`
			StatusID *int64 `json:"status_id"`
		} `json:"references"`
	}
	if err := json.Unmarshal(inventory.Evidence, &evidence); err != nil {
		return nil, err
	}
	types := make(map[int64]string, len(evidence.Workflows))
	for _, w := range evidence.Workflows {
		types[w.ID] = w.Type
	}
	statusTypes := make(map[int64]string, len(evidence.Statuses))
	for _, status := range evidence.Statuses {
		statusTypes[status.ID] = types[status.WorkflowID]
	}
	for _, ref := range evidence.References {
		if ref.StatusID == nil {
			continue // Unknown in the source; preserve it as such.
		}
		if typ := statusTypes[*ref.StatusID]; typ == "" || typ != ref.Type {
			return nil, fmt.Errorf("workflow preflight: %s %d has an invalid Status reference %d; reconcile the missing or mismatched workflow link and export a new review", ref.Type, ref.ID, *ref.StatusID)
		}
	}
	return statusTypes, nil
}

func loadWorkflowReview(inventory WorkflowPreflight, count int) (WorkflowPreflight, error) {
	statusTypes, err := inventory.validatedStatusTypes()
	if err != nil {
		return inventory, err
	}
	path := os.Getenv("FREEFSM_WORKFLOW_MAPPING_FILE")
	if path == "" {
		return inventory, fmt.Errorf("workflow review required before migration 044; export WorkflowPreflight and supply reviewed FREEFSM_WORKFLOW_MAPPING_FILE (snapshot %s)", inventory.Snapshot)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return inventory, fmt.Errorf("read workflow review: %w", err)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := checkWorkflowReviewKeys(decoder, true); err != nil {
		return inventory, fmt.Errorf("invalid workflow review: %w", err)
	}
	var review WorkflowPreflight
	if err = json.Unmarshal(data, &review); err != nil {
		return inventory, fmt.Errorf("invalid workflow review: %w", err)
	}
	if review.Snapshot != inventory.Snapshot || len(statusTypes) != count || len(review.Mappings) != count ||
		!sameWorkflowEvidence(inventory.Evidence, review.Evidence) {
		return inventory, fmt.Errorf("workflow review is stale or incomplete")
	}
	allowed := map[string]bool{}
	for typ, keys := range map[string][]string{"job": {"new", "travel_time", "in_progress", "pending", "completed", "canceled"}, "project": {"new", "in_progress", "pending", "completed", "canceled"}, "estimate": {"draft", "estimate", "sent", "accepted", "rejected", "completed"}, "invoice": {"draft", "invoiced", "sent", "void"}} {
		for _, key := range keys {
			allowed[typ+":"+key] = true
		}
	}
	// Report the first invalid definition in the inventory's numeric ID order.
	for _, id := range slices.Sorted(maps.Keys(statusTypes)) {
		key := review.Mappings[fmt.Sprint(id)]
		if !allowed[key] || !strings.HasPrefix(key, statusTypes[id]+":") {
			return inventory, fmt.Errorf("workflow review has an invalid category for status %d", id)
		}
	}
	inventory.Mappings = review.Mappings
	return inventory, nil
}
