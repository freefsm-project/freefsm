package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/freefsm-project/freefsm/internal/authorization"
)

// As in TestAssignedContactUpgradeContinuity, the installed snapshot format
// survives cutover. Exercise the device transition against that same database.
func TestAssignedContactUpgradePendingReferenceHTTP(t *testing.T) {
	if os.Getenv("FREEFSM_OFFLINE_KEY_TESTS") != "1" {
		t.Skip("set FREEFSM_OFFLINE_KEY_TESTS=1 with a real unlocked Secret Service")
	}
	f, api, token, uid, role, jobs := syncFixture(t, 1)
	ctx := context.Background()
	job := f.client.Job.GetX(ctx, jobs[0])
	contact := func(name string) int64 {
		return f.client.CustomerContact.Create().SetCompanyID(f.company).SetCustomerID(job.CustomerID).SetFirstName(name).SaveX(ctx).ID
	}
	selected, retained := contact("Removed A"), contact("Retained B")
	_, err := f.pool.Exec(ctx, `INSERT INTO authorization_grants(role_id,permission,scope) VALUES($1,'job.field_notes.edit',$2)`, role, authorization.Assigned)
	historyCheck(t, err)
	_, err = f.pool.Exec(ctx, `UPDATE jobs SET customer_contact_id=$1 WHERE id=$2`, selected, job.ID)
	historyCheck(t, err)
	_, err = f.pool.Exec(ctx, `INSERT INTO job_contacts(job_id,contact_id) VALUES($1,$2)`, job.ID, retained)
	historyCheck(t, err)

	// Pin the pre-upgrade encoding: ordered members followed by the selection.
	installed := fmt.Sprintf(`["[\"[9007199254740993, null, null, %d, true, null]/create:false:false\",9007199254740993,\"contact:%d\",\"contact:%d\",\"contact:%d\"]"]`, selected, selected, retained, selected)
	var writes atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "POST" && r.URL.Path == "/__fixture/cutover":
			var anchor string
			err := f.pool.QueryRow(ctx, `SELECT s.baseline #>> '{0,anchor}' FROM job_sync_snapshots s
				JOIN job_sync_tokens t ON t.snapshot_id=s.id WHERE t.kind='cursor'`).Scan(&anchor)
			if err != nil || anchor != installed {
				t.Errorf("expected installed Contact cursor before cutover: %v", err)
				w.WriteHeader(500)
				return
			}
			tag, err := f.pool.Exec(ctx, `DELETE FROM job_contacts WHERE job_id=$1 AND contact_id=$2`, job.ID, selected)
			if err != nil || tag.RowsAffected() != 1 {
				t.Errorf("Contact cutover: affected %d: %v", tag.RowsAffected(), err)
				w.WriteHeader(500)
				return
			}
			w.WriteHeader(204)
		case r.Method == "POST" && r.URL.Path == "/__fixture/reauthorize":
			fresh, err := f.sessions.CreateMobile(ctx, uid, "Reauthorized Contact reader")
			if err != nil {
				t.Error(err)
				w.WriteHeader(500)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"token": fresh})
		case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/field-notes"):
			// Drop the socket only after the real handler has committed.
			result := httptest.NewRecorder()
			api.ServeHTTP(result, r)
			if writes.Add(1) != 1 || result.Code != 200 {
				t.Errorf("unexpected Notes submission: status %d", result.Code)
			}
			conn, _, err := w.(http.Hijacker).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			_ = conn.Close()
		default:
			if r.Method != "GET" && r.URL.Path != "/offline/lease" {
				t.Error("unexpected mutation during Contact cutover")
				w.WriteHeader(405)
				return
			}
			api.ServeHTTP(w, r)
		}
	}))
	defer server.Close()
	input, err := json.Marshal(map[string]string{"url": server.URL, "token": token})
	historyCheck(t, err)
	runCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(runCtx, "node", "../api/v1/testdata/assigned-contact-pending-http.cjs")
	cmd.Stdin = bytes.NewReader(input)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("protected Contact cutover: %v: %s", err, out)
	}
	var accepted bool
	var edits int
	err = f.pool.QueryRow(ctx, `SELECT tech_notes='accepted before cutover',
		(SELECT count(*) FROM authorization_audit WHERE action='job.field_notes.edit' AND target_id=$1)
		FROM jobs WHERE id=$1`, job.ID).Scan(&accepted, &edits)
	historyCheck(t, err)
	if writes.Load() != 1 || !accepted || edits != 1 {
		t.Fatalf("Notes submissions=%d original preserved=%t edits=%d", writes.Load(), accepted, edits)
	}
}
