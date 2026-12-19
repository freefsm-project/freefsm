package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"testing"

	apiv1 "github.com/freefsm-project/freefsm/internal/api/v1"
	"github.com/freefsm-project/freefsm/internal/authorization"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

func TestSubtaskWebsiteReceiptRequiresSubmittingSession(t *testing.T) {
	pool, client, router, sessions, company, admin := permissionHTTPFixture(t)
	ctx := context.Background()
	owner := sessionCookie(t, ctx, sessions, admin)
	customer := client.Customer.Create().SetCompanyID(company).SetDisplayName("Checklist owner").SaveX(ctx)
	job := client.Job.Create().SetCompanyID(company).SetCustomerID(customer.ID).SetJobType("Inspection").SaveX(ctx)
	op := uuid.NewString()
	masterPost(t, router, owner, fmt.Sprintf("/jobs/%d/subtasks", job.ID), url.Values{
		"action": {"add"}, "title": {"Inspect pump"}, "operation_id": {op},
	}, 303)

	path := "/subtask-operations/" + op
	body := requestBody(t, router, owner, "GET", path, 200)
	var receipt authorization.SubtaskReceipt
	if err := json.Unmarshal([]byte(body), &receipt); err != nil {
		t.Fatal(err)
	}
	if receipt.OperationID != op || receipt.Code != "accepted" || receipt.SubtaskID == "" {
		t.Fatalf("unexpected website receipt: %+v", receipt)
	}
	requestBody(t, router, sessionCookie(t, ctx, sessions, admin), "GET", path, 404)
	token, err := sessions.CreateMobile(ctx, admin, "Field client")
	if err != nil {
		t.Fatal(err)
	}
	api := chi.NewRouter()
	api.Mount("/api/v1", apiv1.NewRouter(pool, client, sessions))
	subtaskAPI(t, api, token, "GET", path, nil, 404)
}
