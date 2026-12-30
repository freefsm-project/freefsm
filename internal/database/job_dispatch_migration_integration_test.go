package database

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

func dispatchFixture(t *testing.T) (*DB, context.Context, fileOwnershipTenant) {
	t.Helper()
	ctx := context.Background()
	db := workflowUpgradeFixture(t, "076_job_dispatch")
	seedCommentAdministrator(t, db) // fresh installation's first account
	var a fileOwnershipTenant
	mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT company_id,id FROM users WHERE email='protected@test'`), &a.company, &a.user)
	mustMigrationScan(t, db.Pool.QueryRow(ctx, `INSERT INTO customers(company_id,display_name) VALUES($1,'Dispatch customer') RETURNING id`, a.company), &a.customer)
	return db, ctx, a
}

func dispatchSource(t *testing.T, db *DB, id int64) json.RawMessage {
	t.Helper()
	var source json.RawMessage
	mustMigrationScan(t, db.Pool.QueryRow(context.Background(), `SELECT jsonb_build_object('job',to_jsonb(j),'assignments',
		coalesce((SELECT jsonb_agg(to_jsonb(ja) ORDER BY ja.id) FROM job_assignments ja WHERE ja.job_id=j.id),'[]'))
		FROM jobs j WHERE j.id=$1`, id), &source)
	return source
}

func approveDispatch(t *testing.T, db *DB, reviewer, id int64, source json.RawMessage, plan string) {
	t.Helper()
	ctx := context.Background()
	if err := pgx.BeginFunc(ctx, db.Pool, func(tx pgx.Tx) error {
		return RecordDispatchApproval(ctx, tx, reviewer, id, source, json.RawMessage(plan), "Reviewed original schedule and equal assignee mapping")
	}); err != nil {
		t.Fatal(err)
	}
}

func TestDispatchApprovalPlanValidation(t *testing.T) {
	const valid = `{"start":null,"end":null,"arrival_start":null,"arrival_end":null,"due_date":null,"assignee_ids":[]}`
	if err := validateDispatchPlan(json.RawMessage(valid)); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ from, to string }{
		{`[]`, `null`}, {`[]`, `["1"]`}, {`[]`, `[1,1]`}, {`[]`, `[null]`},
		{`[]`, `[-1]`}, {`[]`, `[1.5]`}, {`[]`, `[],"primary":1`},
		{`"end":null`, `"end":123`}, {`"start":null`, `"start":"2026-01-01T00:00:00"`},
		{`"arrival_end":null`, `"arrival_end":"tomorrow 09:00Z"`},
		{`"arrival_start":null`, `"arrival_start":"2026-01-01T09:00:00+01:60"`},
		{`"due_date":null`, `"due_date":"2025-02-29"`}, {`"due_date":null`, `"other":null`},
	} {
		plan := strings.Replace(valid, tc.from, tc.to, 1)
		if err := validateDispatchPlan(json.RawMessage(plan)); err == nil {
			t.Errorf("accepted malformed plan %s", plan)
		}
	}
}

func TestJobDispatchUpgradeReconcilesBothAssignmentSources(t *testing.T) {
	db, ctx, a := dispatchFixture(t)
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Pool.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	var other int64
	mustMigrationScan(t, db.Pool.QueryRow(ctx, `INSERT INTO users(company_id,email,password_hash,name,role)
		VALUES($1,'other@test','hash','Other','tech') RETURNING id`, a.company), &other)
	first := fmt.Sprintf(`{"user_id":%d,"name":"Administrator"}`, a.user)
	second := fmt.Sprintf(`{"user_id":%d,"name":"Other"}`, other)
	var missing []string
	var reviewed []int64
	var hintConflict int64
	for _, tc := range []struct {
		label, projection string
		rows              []int64
	}{
		{"No JSON entries", `[]`, []int64{a.user}},
		{"Partial JSON", `[` + first + `]`, []int64{a.user, other}},
		{"Missing row", `[` + first + `]`, nil},
		{"Duplicate", `[` + first + `,` + first + `]`, []int64{a.user, other}},
		{"Name conflict", fmt.Sprintf(`[{"user_id":%d,"name":"Other"}]`, a.user), []int64{a.user}},
		{"Preserved conflict", fmt.Sprintf(`[{"user_id":%d,"preserved_user_id":%d}]`, a.user, other), []int64{a.user}},
		{"Matching", `[` + second + `,` + first + `]`, []int64{a.user, other}},
	} {
		var id int64
		mustMigrationScan(t, db.Pool.QueryRow(ctx, `INSERT INTO jobs(company_id,customer_id,job_type,assignments)
			VALUES($1,$2,$3,$4) RETURNING id`, a.company, a.customer, tc.label, tc.projection), &id)
		for _, uid := range tc.rows {
			exec(`INSERT INTO job_assignments(job_id,user_id) VALUES($1,$2)`, id, uid)
		}
		if tc.label != "Matching" {
			missing = append(missing, fmt.Sprint(id))
			reviewed = append(reviewed, id)
		}
		if tc.label == "Preserved conflict" {
			hintConflict = id
		}
	}
	err := db.Migrate(ctx, MigrationFS())
	if err == nil || !strings.Contains(err.Error(), "Job dispatch requires Administrator review for Jobs "+strings.Join(missing, ", ")+":") {
		t.Fatalf("unexpected discrepancy inventory: %v", err)
	}
	var rolledBack bool
	mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT to_regclass('job_dispatch_legacy_approvals') IS NULL
		AND to_regclass('job_dispatch_legacy_inventory') IS NULL
		AND NOT EXISTS(SELECT FROM schema_migrations WHERE name='076_job_dispatch')`), &rolledBack)
	if !rolledBack {
		t.Fatal("unreviewed assignments advanced cutover")
	}
	for _, id := range reviewed {
		ids := fmt.Sprintf("%d,%d", a.user, other)
		if id == hintConflict {
			ids = fmt.Sprint(a.user)
		}
		approveDispatch(t, db, a.user, id, dispatchSource(t, db, id), fmt.Sprintf(
			`{"start":null,"end":null,"arrival_start":null,"arrival_end":null,"due_date":null,"assignee_ids":[%s]}`, ids))
	}
	if err := db.Migrate(ctx, MigrationFS()); err != nil {
		t.Fatal(err)
	}
	var retained bool
	mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT count(*)=7 AND bool_and(
		jsonb_array_length(j.assignments)=CASE WHEN j.id=$1 THEN 1 ELSE 2 END AND
		(i.source->'job'->>'job_type'='Matching')=(a.job_id IS NULL) AND
		(a.job_id IS NULL OR i.source=a.source))
		FROM jobs j JOIN job_dispatch_legacy_inventory i ON i.job_id=j.id
		LEFT JOIN job_dispatch_legacy_approvals a ON a.job_id=j.id`, hintConflict), &retained)
	if !retained {
		t.Fatal("reviewed mappings or original source lost")
	}
	var onlyRecorded bool
	mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT count(*)=1 AND bool_and(user_id=$2)
		FROM job_assignments WHERE job_id=$1`, hintConflict, a.user), &onlyRecorded)
	if !onlyRecorded {
		t.Fatal("conflicting preserved_user_id became an assignment")
	}
}

func TestJobDispatchUpgradeRequiresBoundReadyApproval(t *testing.T) {
	db, ctx, a := dispatchFixture(t)
	var id, other int64
	mustMigrationScan(t, db.Pool.QueryRow(ctx, `INSERT INTO users(company_id,email,password_hash,name,role)
		VALUES($1,'other@test','hash','Other','tech') RETURNING id`, a.company), &other)
	mustMigrationScan(t, db.Pool.QueryRow(ctx, `INSERT INTO jobs(company_id,customer_id,job_type,assignments)
		VALUES($1,$2,'Conflict',jsonb_build_array(jsonb_build_object('user_id',$3::bigint,'preserved_user_id',$4::bigint)))
		RETURNING id`, a.company, a.customer, a.user, other), &id)
	if _, err := db.Pool.Exec(ctx, `INSERT INTO job_assignments(job_id,user_id) VALUES($1,$2)`, id, a.user); err != nil {
		t.Fatal(err)
	}
	refuse := func(message string) {
		t.Helper()
		if err := db.Migrate(ctx, MigrationFS()); err == nil || !strings.Contains(err.Error(), message) {
			t.Fatalf("expected %q: %v", message, err)
		}
	}
	source := dispatchSource(t, db, id)
	const plan = `{"start":null,"end":null,"arrival_start":null,"arrival_end":null,"due_date":null,"assignee_ids":[%s]}`
	approveDispatch(t, db, a.user, id, source, fmt.Sprintf(plan, ""))
	refuse("retain recorded legacy assignee IDs")
	complete := fmt.Sprintf(plan, fmt.Sprint(a.user))
	approveDispatch(t, db, a.user, id, source, complete)
	if _, err := db.Pool.Exec(ctx, `UPDATE job_dispatch_legacy_approvals SET reason='substituted'`); err != nil {
		t.Fatal(err)
	}
	refuse("matching audit")
	approveDispatch(t, db, a.user, id, source, complete)
	if _, err := db.Pool.Exec(ctx, `UPDATE job_assignments SET role='primary' WHERE job_id=$1`, id); err != nil {
		t.Fatal(err)
	}
	refuse("approval is stale")
	source = dispatchSource(t, db, id)
	approveDispatch(t, db, a.user, id, source, complete)
	if _, err := db.Pool.Exec(ctx, `UPDATE authorization_state SET ready=false`); err != nil {
		t.Fatal(err)
	}
	refuse("protected Administrator identity")
	err := pgx.BeginFunc(ctx, db.Pool, func(tx pgx.Tx) error {
		return RecordDispatchApproval(ctx, tx, a.user, id, source, json.RawMessage(complete), "Pending review")
	})
	if err == nil || !strings.Contains(err.Error(), "protected Administrator identity") {
		t.Fatalf("pending membership could stage review: %v", err)
	}
}

func TestJobDispatchUpgradeStopsMalformedAssignmentEntries(t *testing.T) {
	db, ctx, a := dispatchFixture(t)
	var id int64
	mustMigrationScan(t, db.Pool.QueryRow(ctx, `INSERT INTO jobs(company_id,customer_id,job_type,assignments)
		VALUES($1,$2,'Malformed','[null,42,"person"]') RETURNING id`, a.company, a.customer), &id)
	approveDispatch(t, db, a.user, id, dispatchSource(t, db, id),
		`{"start":null,"end":null,"arrival_start":null,"arrival_end":null,"due_date":null,"assignee_ids":[]}`)
	err := db.Migrate(ctx, MigrationFS())
	if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("Job dispatch requires Administrator review for Jobs %d: malformed legacy assignment", id)) {
		t.Fatalf("malformed entries did not stop for review: %v", err)
	}
}

func TestJobDispatchUpgradeStopsAmbiguityAndPreservesSource(t *testing.T) {
	db, ctx, a := dispatchFixture(t)
	var id int64
	mustMigrationScan(t, db.Pool.QueryRow(ctx, `INSERT INTO jobs(company_id,customer_id,job_type,start_time,end_time,arrival_window_start,arrival_window_end) VALUES($1,$2,'Historical interval','2020-11-01T01:30:00-05:00','2020-11-01T02:15:00-05:00','2020-11-01T04:00:00Z','2020-11-01T05:00:00Z') RETURNING id`, a.company, a.customer), &id)
	var assignmentID int64
	mustMigrationScan(t, db.Pool.QueryRow(ctx, `INSERT INTO job_assignments(job_id,user_id,role) VALUES($1,$2,'primary') RETURNING id`, id, a.user), &assignmentID)
	var disabledLegacy int64
	mustMigrationScan(t, db.Pool.QueryRow(ctx, `INSERT INTO users(company_id,email,password_hash,name,role,is_active) VALUES($1,'disabled-legacy36@test','hash','Recorded disabled assignee','tech',false) RETURNING id`, a.company), &disabledLegacy)
	if _, err := db.Pool.Exec(ctx, `UPDATE jobs SET assignments=jsonb_build_array(jsonb_build_object('user_id',$2::bigint,'name','Recorded disabled assignee')) WHERE id=$1`, id, disabledLegacy); err != nil {
		t.Fatal(err)
	}
	var before, after string
	if _, err := db.Pool.Exec(ctx, `UPDATE users SET last_schedule_tab='map',last_schedule_period='week' WHERE id=$1`, a.user); err != nil {
		t.Fatal(err)
	}
	var locationID int64
	mustMigrationScan(t, db.Pool.QueryRow(ctx, `INSERT INTO locations(company_id,object_type,object_id,title,latitude,longitude) VALUES($1,'customer',$2,'Recorded schedule site',0,0) RETURNING id`, a.company, a.customer), &locationID)
	mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT to_jsonb(j)::text FROM jobs j WHERE id=$1`, id), &before)
	err := db.Migrate(ctx, MigrationFS())
	if err == nil || !strings.Contains(err.Error(), "dispatch requires Administrator review") {
		t.Fatalf("ambiguous window did not stop cutover: %v", err)
	}
	mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT to_jsonb(j)::text FROM jobs j WHERE id=$1`, id), &after)
	if before != after {
		t.Fatal("failed cutover changed original facts")
	}
	// Explicit current review preserves the source, existing identifiers and the
	// selected fold instant. It records no historical overlap acknowledgment.
	approveDispatch(t, db, a.user, id, dispatchSource(t, db, id), fmt.Sprintf(`{"start":"2020-11-01T01:30:00-05:00","end":"2020-11-01T02:15:00-05:00","arrival_start":"2020-11-01T01:00:00-05:00","arrival_end":"2020-11-01T01:45:00-05:00","due_date":"2020-11-02","assignee_ids":[%d,%d]}`, a.user, disabledLegacy))
	if err := db.CheckMigrationSource(ctx); err != nil {
		t.Fatal(err)
	}
	var grantsBefore, grantsAfter int
	mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT count(*) FROM authorization_grants g JOIN authorization_roles r ON r.id=g.role_id WHERE NOT r.protected`), &grantsBefore)
	if err := db.Migrate(ctx, MigrationFS()); err != nil {
		t.Fatal(err)
	}
	var preserved bool
	mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT i.source->'job'=$2::jsonb AND j.start_time='2020-11-01T06:30:00Z'::timestamptz AND j.end_time='2020-11-01T07:15:00Z'::timestamptz AND j.arrival_window_start='2020-11-01T06:00:00Z'::timestamptz AND j.due_date='2020-11-02'::date AND NOT EXISTS(SELECT 1 FROM job_dispatch_reviews) AND NOT EXISTS(SELECT 1 FROM authorization_audit WHERE action='job.schedule') FROM jobs j JOIN job_dispatch_legacy_inventory i ON i.job_id=j.id WHERE j.id=$1`, id, before), &preserved)
	if !preserved {
		t.Fatal("reviewed mapping lost source, shifted fold instant or invented acknowledgment")
	}
	var sameAssignment bool
	mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM job_assignments WHERE id=$1 AND job_id=$2 AND user_id=$3 AND role='primary') AND EXISTS(SELECT 1 FROM jobs WHERE id=$2 AND assignments @> jsonb_build_array(jsonb_build_object('user_id',$3::bigint)))`, assignmentID, id, a.user), &sameAssignment)
	if !sameAssignment {
		t.Fatal("cutover lost recorded assignment identity or reviewed equal set")
	}
	var retainedUnavailable bool
	mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM job_assignments a JOIN users u ON u.id=a.user_id WHERE a.job_id=$1 AND u.id=$2 AND NOT u.is_active)`, id, disabledLegacy), &retainedUnavailable)
	if !retainedUnavailable {
		t.Fatal("reviewed legacy disabled assignment was lost or enabled")
	}
	var newJob int64
	mustMigrationScan(t, db.Pool.QueryRow(ctx, `INSERT INTO jobs(company_id,customer_id,job_type) VALUES($1,$2,'Post-cutover assignment guard') RETURNING id`, a.company, a.customer), &newJob)
	if _, err := db.Pool.Exec(ctx, `INSERT INTO job_assignments(job_id,user_id) VALUES($1,$2)`, newJob, disabledLegacy); err == nil || !strings.Contains(err.Error(), "unavailable") {
		t.Fatalf("new disabled assignment guard not restored: %v", err)
	}
	mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT count(*) FROM authorization_grants g JOIN authorization_roles r ON r.id=g.role_id WHERE NOT r.protected`), &grantsAfter)
	if grantsAfter != grantsBefore {
		t.Fatal("upgrade granted nonprotected permissions")
	}
	var presentationPreserved bool
	mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE id=$1 AND last_schedule_tab='map' AND last_schedule_period='week') AND EXISTS(SELECT 1 FROM locations WHERE id=$2 AND title='Recorded schedule site' AND latitude=0 AND longitude=0)`, a.user, locationID), &presentationPreserved)
	if !presentationPreserved {
		t.Fatal("upgrade changed saved schedule presentation or provider coordinates")
	}
}
