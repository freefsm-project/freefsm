package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/freefsm-project/freefsm/internal/authorization"
	"github.com/freefsm-project/freefsm/internal/database"
	"github.com/freefsm-project/freefsm/internal/instancecontrol"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"
)

func TestUpgradeReviewStrictInput(t *testing.T) {
	for _, bad := range []string{
		`"reviewer_id":1`, `"job_id":1,"job_id":2`, `"job_id":1,"plan":{}`,
		`"job_id":1,"source":{},"plan":{"start":null,"start":"now"},"reason":"x"`,
	} {
		action := "dispatch-review"
		if strings.Contains(bad, "source") {
			action = "approve-dispatch"
		}
		if _, err := readUpgradeInput(action, strings.NewReader(`{"email":"a","password":"b",`+bad+`}`)); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
}

func TestUpgradeReviewRequiresStoppedService(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	t.Setenv("FREEFSM_STATE_DIR", filepath.Join(root, "state"))
	t.Setenv("FREEFSM_UPLOAD_DIR", filepath.Join(root, "uploads"))
	t.Setenv("FREEFSM_SESSION_SECRET", "test-only")
	t.Setenv("FREEFSM_SETUP_TOKEN", "test-only")
	t.Setenv("FREEFSM_LOG_FILE", "")
	ctrl, err := instancecontrol.New(filepath.Join(root, "state"))
	if err != nil {
		t.Fatal(err)
	}
	release, err := ctrl.ServiceLock()
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	oldFlags, oldArgs, oldLogger := flag.CommandLine, os.Args, slog.Default()
	defer func() { flag.CommandLine, os.Args = oldFlags, oldArgs; slog.SetDefault(oldLogger) }()
	for _, tc := range []struct{ extra, want string }{{"-migrate", "only accepts -config"}, {"", "another service"}} {
		flag.CommandLine = flag.NewFlagSet("freefsm", flag.ContinueOnError)
		os.Args = []string{"freefsm", "-upgrade-review", "review"}
		if tc.extra != "" {
			os.Args = append(os.Args, tc.extra)
		}
		if err := run(t.Context(), new(processPhase)); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("expected %q, got %v", tc.want, err)
		}
	}
}

func upgradeReviewDatabase(t *testing.T) *database.DB {
	t.Helper()
	dsn := os.Getenv("FREEFSM_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set FREEFSM_TEST_DATABASE_URL")
	}
	ctx := context.Background()
	root, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(root.Close)
	schema := fmt.Sprintf("upgrade_review_%d", time.Now().UnixNano())
	if _, err := root.Exec(ctx, `CREATE SCHEMA `+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := root.Exec(ctx, `DROP SCHEMA `+schema+` CASCADE`); err != nil {
			t.Error(err)
		}
	})
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return &database.DB{Pool: pool}
}

func TestUpgradeReviewDispatchCheckpoint(t *testing.T) {
	db := upgradeReviewDatabase(t)
	ctx := t.Context()
	all := database.MigrationFS()
	names, err := fs.Glob(all, "*.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	before := func(stop string) {
		t.Helper()
		old := fstest.MapFS{}
		for _, name := range names {
			if name >= stop {
				break
			}
			b, err := fs.ReadFile(all, name)
			if err != nil {
				t.Fatal(err)
			}
			old[name] = &fstest.MapFile{Data: b}
		}
		if err := db.Migrate(ctx, old); err != nil {
			t.Fatal(err)
		}
	}
	before("055_")
	const password = "Synthetic-test-1!"
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO users(id,company_id,email,name,password_hash,role,is_active,force_password_change)
		SELECT v.id,c.id,v.email,v.email,$1,v.role,v.active,v.forced FROM (SELECT id FROM companies ORDER BY id LIMIT 1) c
		CROSS JOIN (VALUES (101,'admin@test','admin',true,false),(102,'worker@test','tech',true,false),
			(103,'inactive@test','admin',false,false),(104,'forced@test','admin',true,true)) v(id,email,role,active,forced)`, string(hash)); err != nil {
		t.Fatal(err)
	}
	if err := checkUpgradeCheckpoint(ctx, db); err == nil {
		t.Fatal("accepted an earlier checkpoint")
	}
	before("076_job_dispatch.up.sql")
	if _, err := db.Pool.Exec(ctx, `INSERT INTO customers(id,company_id,display_name) SELECT 201,company_id,'Review' FROM users WHERE id=101;
		INSERT INTO jobs(id,company_id,customer_id,job_type) SELECT 301,company_id,201,'Review' FROM users WHERE id=101;
		INSERT INTO job_assignments(job_id,user_id,role) VALUES(301,102,'primary')`); err != nil {
		t.Fatal(err)
	}
	stop := func() {
		t.Helper()
		if err := db.Migrate(ctx, all); err == nil || !strings.Contains(err.Error(), "dispatch requires Administrator review") {
			t.Fatalf("missing dispatch stop: %v", err)
		}
		if err := db.CheckMigrationSource(ctx); err != nil {
			t.Fatal(err)
		}
	}
	stop()
	if _, err := authorization.New(db.Pool).Review(ctx, authorization.Actor{UserID: 101, Channel: "maintenance"}); err == nil {
		t.Fatal("supplied user ID alone authorized maintenance")
	}
	type fields = map[string]any
	call := func(action string, in fields, success bool) []byte {
		t.Helper()
		if in["email"] == nil {
			in["email"] = "admin@test"
		}
		if in["password"] == nil {
			in["password"] = password
		}
		file, err := os.CreateTemp(t.TempDir(), "private")
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		if err := json.NewEncoder(file).Encode(in); err != nil {
			t.Fatal(err)
		}
		if _, err := file.Seek(0, 0); err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		err = runUpgradeReview(ctx, db, action, file, &out)
		if (err == nil) != success || (!success && out.Len() > 0) || strings.Contains(out.String(), password) || bytes.Contains(out.Bytes(), hash) {
			t.Fatalf("%s expected success=%t: %v", action, success, err)
		}
		return out.Bytes()
	}
	for _, email := range []string{"worker@test", "inactive@test", "forced@test"} {
		call("review", fields{"email": email}, false)
	}
	call("review", fields{"password": "wrong"}, false)
	call("dispatch-review", fields{"job_id": 301}, false)
	svc := authorization.New(db.Pool)
	proof, actor, err := authenticateUpgradeReviewer(ctx, svc, "admin@test", password)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Review(proof, actor); err != nil {
		t.Fatal(err)
	}
	// A credential round trip restores the same email and password but
	// invalidates the earlier proof through the credential revision trigger.
	if _, err := db.Pool.Exec(ctx, `UPDATE users SET email='changed@test' WHERE id=101;
		UPDATE users SET email='admin@test' WHERE id=101`); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Review(proof, actor); !errors.Is(err, authorization.ErrForbidden) {
		t.Fatalf("revoked maintenance proof read the inventory: %v", err)
	}
	snapshot := func() string {
		t.Helper()
		var review authorization.Review
		if err := json.Unmarshal(call("review", fields{}, true), &review); err != nil || len(review.Users) != 4 || review.Ready || review.Snapshot == "" {
			t.Fatalf("pending inventory: %v", err)
		}
		return review.Snapshot
	}
	initial := snapshot()
	if err := svc.ApproveUser(proof, actor, 101, 1, initial); !errors.Is(err, authorization.ErrForbidden) {
		t.Fatalf("revoked maintenance proof accepted with a fresh snapshot: %v", err)
	}
	call("save-role", fields{"snapshot": initial, "role_id": 3, "name": "Viewer", "grants": []authorization.Grant{{Permission: "administration", Scope: authorization.Sealed}}}, false)
	call("save-role", fields{"snapshot": initial, "role_id": 3, "name": "Viewer", "grants": []authorization.Grant{{Permission: "customer.view", Scope: authorization.All}}}, true)
	call("approve-user", fields{"snapshot": initial, "user_id": 101, "role_id": 1}, false)
	approve := func(user, role int) {
		t.Helper()
		call("approve-user", fields{"snapshot": snapshot(), "user_id": user, "role_id": role}, true)
	}
	approve(101, 4)
	approve(102, 3)
	approve(104, 1)
	call("cutover", fields{"snapshot": snapshot()}, false) // disabled account still missing
	approve(103, 4)
	call("cutover", fields{"snapshot": snapshot()}, false) // forced-change only
	approve(101, 1)
	approved := snapshot()
	call("cutover", fields{"snapshot": approved}, true)
	call("cutover", fields{"snapshot": approved}, false)
	stop() // activation alone never approves a dispatch plan
	call("dispatch-review", fields{"job_id": 301, "email": "worker@test"}, false)
	var displayed struct {
		Source json.RawMessage `json:"source"`
	}
	if err := json.Unmarshal(call("dispatch-review", fields{"job_id": 301}, true), &displayed); err != nil {
		t.Fatal(err)
	}
	plan := json.RawMessage(`{"start":null,"end":null,"arrival_start":null,"arrival_end":null,"due_date":"2026-09-10","assignee_ids":[102]}`)
	decision := fields{"job_id": 301, "source": fields{}, "plan": plan, "reason": "Preserve assigned worker without primary status"}
	call("approve-dispatch", decision, false)
	decision["source"] = displayed.Source
	decision["email"] = "worker@test"
	call("approve-dispatch", decision, false)
	decision["email"] = "admin@test"
	// Give the protected reviewer an exact source from a different company.
	// Neither the read nor the write may cross the company boundary.
	if _, err := db.Pool.Exec(ctx, `INSERT INTO companies(id,name,slug) VALUES(401,'Other','other-review');
		INSERT INTO customers(id,company_id,display_name) VALUES(202,401,'Other');
		INSERT INTO jobs(id,company_id,customer_id,job_type) VALUES(302,401,202,'Other')`); err != nil {
		t.Fatal(err)
	}
	var otherSource json.RawMessage
	if err := db.Pool.QueryRow(ctx, `SELECT jsonb_build_object('job',to_jsonb(j),'assignments','[]'::jsonb)
		FROM jobs j WHERE id=302`).Scan(&otherSource); err != nil {
		t.Fatal(err)
	}
	call("dispatch-review", fields{"job_id": 302}, false)
	call("approve-dispatch", fields{"job_id": 302, "source": otherSource, "reason": "Review other job",
		"plan": json.RawMessage(`{"start":null,"end":null,"arrival_start":null,"arrival_end":null,"due_date":null,"assignee_ids":[]}`)}, false)
	var untouched bool
	if err := db.Pool.QueryRow(ctx, `SELECT to_regclass('job_dispatch_legacy_approvals') IS NULL AND NOT EXISTS(
		SELECT FROM authorization_audit WHERE action='cutover.dispatch.approve')`).Scan(&untouched); err != nil || !untouched {
		t.Fatalf("denial left dispatch evidence: %v", err)
	}
	// nextval survives rollback, proving the failure occurred at the audit
	// insert after staging the actual decision.
	if _, err := db.Pool.Exec(ctx, `CREATE SEQUENCE dispatch_audit_attempt;
		ALTER TABLE authorization_audit ADD CONSTRAINT reject_dispatch_audit
		CHECK (CASE WHEN action='cutover.dispatch.approve' THEN nextval('dispatch_audit_attempt')<0 ELSE true END)`); err != nil {
		t.Fatal(err)
	}
	call("approve-dispatch", decision, false)
	if err := db.Pool.QueryRow(ctx, `SELECT is_called AND to_regclass('job_dispatch_legacy_approvals') IS NULL
		AND NOT EXISTS(SELECT FROM authorization_audit WHERE action='cutover.dispatch.approve')
		AND NOT EXISTS(SELECT FROM schema_migrations WHERE name='076_job_dispatch')
		FROM dispatch_audit_attempt`).Scan(&untouched); err != nil || !untouched {
		t.Fatalf("failed audit did not roll back dispatch staging: %v", err)
	}
	if _, err := db.Pool.Exec(ctx, `ALTER TABLE authorization_audit DROP CONSTRAINT reject_dispatch_audit;
		DROP SEQUENCE dispatch_audit_attempt`); err != nil {
		t.Fatal(err)
	}
	stop()
	call("approve-dispatch", decision, true)
	for range 2 {
		if err := db.CheckMigrationSource(ctx); err != nil {
			t.Fatal(err)
		}
		if err := db.Migrate(ctx, all); err != nil {
			t.Fatal(err)
		}
	}
	call("approve-dispatch", decision, false)
	var ok bool
	err = db.Pool.QueryRow(ctx, `SELECT (SELECT ready FROM authorization_state)
		AND (SELECT count(*)=4 AND bool_and(approved_by=101) FROM authorization_reviews)
		AND (SELECT NOT is_active AND authorization_role_id=4 FROM users WHERE id=103)
		AND (SELECT count(*)=1 AND bool_and(permission='customer.view' AND scope='A') FROM authorization_grants WHERE role_id=3)
		AND (SELECT count(*)=8 AND bool_and(actor_kind='product-user' AND actor_id=101) FROM authorization_audit WHERE channel='maintenance')
		AND NOT EXISTS(SELECT FROM sessions) AND NOT EXISTS(SELECT FROM job_dispatch_reviews)
		AND NOT EXISTS(SELECT FROM authorization_audit WHERE action='job.schedule')
		AND EXISTS(SELECT FROM jobs j JOIN job_dispatch_legacy_approvals a ON a.job_id=j.id
			JOIN job_dispatch_legacy_inventory i ON i.job_id=j.id WHERE j.id=301 AND j.due_date='2026-09-10'
			AND a.reviewer_id=101 AND a.source=$1::jsonb AND i.source=a.source AND a.plan=$2::jsonb AND a.reason=$3)`, displayed.Source, plan, decision["reason"]).Scan(&ok)
	if err != nil || !ok {
		t.Fatalf("reviewed activation, evidence or rerun mismatch: %v", err)
	}
}
