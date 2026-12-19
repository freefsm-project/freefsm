package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"testing"

	apiv1 "github.com/freefsm-project/freefsm/internal/api/v1"
	"github.com/freefsm-project/freefsm/internal/authorization"
	"github.com/google/uuid"
)

func TestReceiptRecoveryAuthorizationHTTP(t *testing.T) {
	pool, client, _, sessions, company, admin := permissionHTTPFixture(t)
	ctx := context.Background()
	api := apiv1.NewRouter(pool, client, sessions)
	other := client.User.Create().SetCompanyID(company).SetName("Other").SetEmail("other95@test").SetPasswordHash("hash").SetRole("tech").SaveX(ctx)
	customer := client.Customer.Create().SetCompanyID(company).SetDisplayName("Owner").SaveX(ctx)
	job := client.Job.Create().SetCompanyID(company).SetCustomerID(customer.ID).SetJobType("Checklist").SaveX(ctx)
	auth := authorization.New(pool)
	actor := authorization.Actor{UserID: admin}
	role, err := auth.SaveRole(ctx, actor, 0, "Receipt observer", []authorization.Grant{{Permission: "job.view", Scope: authorization.All}})
	historyCheck(t, err)
	historyCheck(t, auth.AssignUser(ctx, actor, other.ID, role))
	add, err := auth.SubmitSubtask(ctx, actor, job.ID, authorization.SubtaskCommand{OperationID: uuid.NewString(), Action: "add", Title: "Private task"})
	historyCheck(t, err)
	checklist, err := auth.Subtasks(ctx, actor, job.ID)
	historyCheck(t, err)
	op := uuid.NewString()
	command, err := json.Marshal(map[string]any{"operation_id": op, "completion_revision": checklist.Entries[0].CompletionRevision, "completed": true})
	historyCheck(t, err)
	target := fmt.Sprintf("/jobs/%d/subtasks/%s", job.ID, add.SubtaskID)
	receipt := "/subtask-operations/" + op
	const header = "X-FreeFSM-Session-Epoch"
	login := func(user int64) string {
		t.Helper()
		token, err := sessions.CreateMobile(ctx, user, "Same device label")
		historyCheck(t, err)
		return token
	}
	call := func(token, epoch, method, path string, body []byte, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, bytes.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Content-Type", "application/json")
		if method == "DELETE" {
			r.Header.Set("Operation-ID", uuid.NewString())
		}
		if epoch != "" {
			r.Header.Set(header, epoch)
		}
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s: got %d, want %d: %s", method, path, w.Code, status, w.Body.String())
		}
		current := w.Header().Get(header)
		if status == 401 {
			if current != "" {
				t.Fatal("unauthenticated response disclosed epoch")
			}
		} else if uuid.Validate(current) != nil || epoch != "" && current != epoch {
			t.Fatalf("unexpected authenticated epoch %q for %s %d", current, path, status)
		}
		return w
	}

	original := login(admin)
	old := call(original, "", "PATCH", target, command, 200).Header().Get(header)
	initial := call(original, old, "GET", receipt, nil, 200)
	if !bytes.Contains(initial.Body.Bytes(), []byte(add.SubtaskID)) || bytes.Contains(initial.Body.Bytes(), []byte("Private task")) {
		t.Fatalf("unexpected receipt: %s", initial.Body.String())
	}
	call(login(admin), old, "GET", receipt, nil, 404)
	call(login(other.ID), old, "GET", receipt, nil, 404)

	_, err = pool.Exec(ctx, `UPDATE session_instance SET epoch=gen_random_uuid(); DELETE FROM sessions`)
	historyCheck(t, err)
	fresh := login(admin)
	// A stale epoch on logout must fail before revoking even a valid fresh bearer.
	locked := call(fresh, old, "DELETE", "/session", nil, 401)
	var denial struct {
		Error struct {
			Code        string `json:"code"`
			Disposition string `json:"recovery_disposition"`
		} `json:"error"`
	}
	historyCheck(t, json.Unmarshal(locked.Body.Bytes(), &denial))
	if denial.Error.Code != "instance_restored" || denial.Error.Disposition != "locked_review" {
		t.Fatal(locked.Body.String())
	}
	current := call(fresh, "", "GET", "/me", nil, 200).Header().Get(header)
	if current == old {
		t.Fatal("restore did not rotate epoch")
	}
	call(original, current, "GET", receipt, nil, 401)
	call(login(other.ID), current, "GET", receipt, nil, 404)
	recovered := call(fresh, current, "GET", receipt, nil, 200)
	if recovered.Body.String() != initial.Body.String() {
		t.Fatalf("restored receipt changed: %s", recovered.Body.String())
	}
	call(fresh, current, "PATCH", target, command, 409)
}
