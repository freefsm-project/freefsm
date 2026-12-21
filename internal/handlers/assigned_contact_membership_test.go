package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
)

func TestAssignedContactUpgradeContinuity(t *testing.T) {
	f, api, token, _, _, jobs := syncFixture(t, 2)
	ctx := context.Background()
	job := f.client.Job.GetX(ctx, jobs[1])
	selected := f.client.CustomerContact.Create().SetCompanyID(f.company).SetCustomerID(job.CustomerID).SetFirstName("Selected").SaveX(ctx)
	if _, err := f.pool.Exec(ctx, `UPDATE jobs SET customer_contact_id=$1 WHERE id=$2`, selected.ID, job.ID); err != nil {
		t.Fatal(err)
	}
	first := syncGet(t, api, token, "?page_size=1", 200)
	query := "?page_size=1&page=" + *first.Next

	// Installed pre-upgrade anchors: no selection on Job 0, one explicit
	// member also selected on Job 1. Keep the original payload and tokens.
	const empty = `["[\"[9007199254740993, null, null, null, true, null]/create:false:false\",9007199254740993]"]`
	selectedAnchor := fmt.Sprintf(`["[\"[9007199254740993, null, null, %d, true, null]/create:false:false\",9007199254740993,\"contact:%d\",\"contact:%d\"]"]`, selected.ID, selected.ID, selected.ID)
	if _, err := f.pool.Exec(ctx, `UPDATE job_sync_snapshots SET baseline =
		jsonb_set(jsonb_set(baseline,'{0,anchor}',to_jsonb($1::text)),'{1,anchor}',to_jsonb($2::text))
		WHERE id=(SELECT snapshot_id FROM job_sync_tokens WHERE token=$3)`, empty, selectedAnchor, *first.Next); err != nil {
		t.Fatal(err)
	}
	last := syncGet(t, api, token, query, 200)
	if got := last.Records[0]["masters"].(map[string]any)["contact"].(map[string]any)["name"]; got != "Selected" {
		t.Fatalf("lost authorized selection: %v", got)
	}
	cursor := "?page_size=1&cursor=" + *last.Cursor
	child := syncGet(t, api, token, cursor, 200)
	if len(child.Records) != 0 || len(child.Removed) != 0 {
		t.Fatalf("upgrade manufactured a change: %+v", child)
	}
	// Clear only the selection, retaining exactly the same membership.
	if _, err := f.pool.Exec(ctx, `UPDATE jobs SET customer_contact_id=NULL WHERE id=$1`, job.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `INSERT INTO job_contacts(job_id,contact_id) VALUES($1,$2)`, job.ID, selected.ID); err != nil {
		t.Fatal(err)
	}
	continuityResnapshot(t, continuityRequest(api, token, cursor))
	if _, err := f.pool.Exec(ctx, `UPDATE jobs SET customer_contact_id=$1 WHERE id=$2`, selected.ID, job.ID); err != nil {
		t.Fatal(err)
	}
	continuityResnapshot(t, continuityRequest(api, token, "?page_size=1&cursor="+*child.Cursor))
}

func TestAssignedContactMembership(t *testing.T) {
	f, api, token, _, _, jobs := syncFixture(t, 1)
	ctx := context.Background()
	job := f.client.Job.GetX(ctx, jobs[0])
	contact := func(name string) int64 {
		return f.client.CustomerContact.Create().SetCompanyID(f.company).SetCustomerID(job.CustomerID).SetFirstName(name).SaveX(ctx).ID
	}
	retained := contact("Retained B")
	selected := contact("Removed A")
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := f.pool.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`UPDATE jobs SET customer_contact_id=$1 WHERE id=$2`, selected, job.ID)
	exec(`INSERT INTO job_contacts(job_id,contact_id) VALUES($1,$2)`, job.ID, retained)
	detail := func() map[string]any {
		t.Helper()
		w := serviceAPIRequest(api, token, "GET", fmt.Sprintf("/jobs/%d/master-context", job.ID), nil)
		var response struct {
			Data map[string]any `json:"data"`
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &response) != nil {
			t.Fatalf("master context: %d %s", w.Code, w.Body)
		}
		return response.Data
	}
	if got := detail()["contact"].(map[string]any)["name"]; got != "Removed A" {
		t.Fatalf("expected recorded selection, got %v", got)
	}
	before := syncGet(t, api, token, "", 200)
	original := before.Records[0]["masters"].(map[string]any)["contact"].(map[string]any)
	if original["name"] != "Removed A" {
		t.Fatalf("wrong sync selection: %v", original)
	}
	exec(`DELETE FROM job_contacts WHERE job_id=$1 AND contact_id=$2`, job.ID, selected)
	checkRetained := func(masters map[string]any) {
		t.Helper()
		contacts := masters["contacts"].([]any)
		if _, present := masters["contact"]; present || len(contacts) != 1 || contacts[0].(map[string]any)["name"] != "Retained B" {
			t.Fatalf("expected only B without a selection: %v", masters)
		}
	}
	checkRetained(detail())
	lost := serviceAPIRequest(api, token, "GET", "/sync/jobs?cursor="+*before.Cursor, nil)
	if lost.Code != 409 {
		t.Fatalf("expected resnapshot: %d %s", lost.Code, lost.Body)
	}
	assertContains(t, lost.Body.String(), "purge_and_resnapshot")
	after := syncGet(t, api, token, "", 200)
	checkRetained(after.Records[0]["masters"].(map[string]any))
	for _, secret := range []string{"Removed A", original["id"].(string)} {
		assertNotContains(t, lost.Body.String(), secret)
		assertNotContains(t, fmt.Sprint(after.Records), secret)
	}

	// Clearing an already-invisible selection must not signal an authority change.
	exec(`UPDATE jobs SET customer_contact_id=NULL WHERE id=$1`, job.ID)
	delta := syncGet(t, api, token, "?cursor="+*after.Cursor, 200)
	if len(delta.Records) != 0 || len(delta.Removed) != 0 {
		t.Fatalf("stale selection affected sync: %+v", delta)
	}
}
