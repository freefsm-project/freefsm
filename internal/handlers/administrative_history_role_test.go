package handlers

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"testing"

	"github.com/freefsm-project/freefsm/internal/authorization"
)

func TestAdministrativeHistoryIgnoresLegacyRoleHTTP(t *testing.T) {
	pool, client, web, sessions, company, admin := permissionHTTPFixture(t)
	ctx := context.Background()
	cookie := sessionCookie(t, ctx, sessions, admin)
	customer := client.Customer.Create().SetCompanyID(company).SetDisplayName("History customer").SaveX(ctx)
	fieldPost(t, web, cookie, "/estimates", url.Values{
		"title": {"Customer-only estimate"}, "customer_id": {fmt.Sprint(customer.ID)},
		"line_items": {"[]"}, "tax_rate": {"0"},
	}, 303)
	estimateID := client.Estimate.Query().OnlyIDX(ctx)
	source := fmt.Sprintf("/estimates/%d", estimateID)
	converted := fieldPost(t, web, cookie, source+"/convert", url.Values{"idempotency_key": {newOperationKey()}}, 303)
	invoice := strings.Split(converted.Header().Get("Location"), "?")[0]
	invoiceID := client.Invoice.Query().OnlyIDX(ctx)
	_, err := pool.Exec(ctx, `INSERT INTO activity_logs(company_id,actor_id,object_type,object_id,action,metadata) VALUES
		($1,$2,'estimate',$3,'updated','{"entity_name":"Recorded source","actor_name":"Original author"}'),
		($1,$2,'invoice',$4,'updated','{"entity_name":"Recorded destination"}')`, company, admin, estimateID, invoiceID)
	historyCheck(t, err)

	svc := authorization.New(pool)
	actor := authorization.Actor{UserID: admin}
	reader, err := svc.SaveRole(ctx, actor, 0, "History invoice readers", []authorization.Grant{{Permission: "invoice.view", Scope: authorization.All}})
	historyCheck(t, err)
	const history = "/settings/activity/history"
	lineage := fmt.Sprintf("%s?object_type=invoice&object_id=%d&conversion=1", history, invoiceID)
	for _, label := range []string{"dispatcher", "tech"} {
		t.Run(label, func(t *testing.T) {
			user := client.User.Create().SetCompanyID(company).SetName("History reviewer").SetEmail(label + "@history.test").SetPasswordHash("hash").SetRole(label).SaveX(ctx)
			historyCheck(t, svc.AssignUser(ctx, actor, user.ID, 1))
			viewer := sessionCookie(t, ctx, sessions, user.ID)
			for name, path := range map[string]string{"history": history + "?action=updated", "lineage": lineage} {
				t.Run(name, func(t *testing.T) {
					body := requestBody(t, web, viewer, "GET", path, 200)
					assertContains(t, body, "Original author")
					assertContains(t, body, "Recorded source")
					assertNotContains(t, body, `href="`+source+`"`)
					assertContains(t, body, `href="`+invoice+`">Recorded destination</a>`)
				})
			}
			historyCheck(t, svc.AssignUser(ctx, actor, user.ID, reader))
			expectStatus(t, web, viewer, "GET", lineage, 403)
		})
	}
}
