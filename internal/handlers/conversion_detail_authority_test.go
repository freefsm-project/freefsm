package handlers

import (
	"context"
	"fmt"
	"net/url"
	"testing"

	"github.com/freefsm-project/freefsm/internal/authorization"
)

func TestConversionDetailControlsIgnoreLegacyRoleHTTP(t *testing.T) {
	pool, client, web, sessions, company, admin := permissionHTTPFixture(t)
	ctx := context.Background()
	customer := client.Customer.Create().SetCompanyID(company).SetDisplayName("Document owner").SaveX(ctx)
	estimate := client.Estimate.Create().SetCompanyID(company).SetCustomerID(customer.ID).SetTitle("Active estimate").SaveX(ctx)
	source := client.Estimate.Create().SetCompanyID(company).SetCustomerID(customer.ID).SetTitle("Converted estimate").SaveX(ctx)
	fieldPost(t, web, sessionCookie(t, ctx, sessions, admin), fmt.Sprintf("/estimates/%d/convert", source.ID), url.Values{"idempotency_key": {newOperationKey()}}, 303)
	estimatePath := fmt.Sprintf("/estimates/%d", estimate.ID)
	invoicePath := fmt.Sprintf("/invoices/%d", client.Invoice.Query().OnlyIDX(ctx))

	svc := authorization.New(pool)
	actor := authorization.Actor{UserID: admin}
	grants := []authorization.Grant{
		{Permission: "estimate.view", Scope: authorization.All},
		{Permission: "invoice.view", Scope: authorization.All},
		{Permission: "estimate.convert", Scope: authorization.All},
		{Permission: "invoice.create", Scope: authorization.All},
		{Permission: "invoice.revert", Scope: authorization.All},
	}
	role, err := svc.SaveRole(ctx, actor, 0, "Document reviewers", grants)
	historyCheck(t, err)
	viewer, err := svc.SaveRole(ctx, actor, 0, "Document readers", grants[:2])
	historyCheck(t, err)
	withoutCreate, err := svc.SaveRole(ctx, actor, 0, "Reviewers without Invoice creation", grants[:3])
	historyCheck(t, err)
	for _, label := range []string{"tech", "dispatcher"} {
		user := client.User.Create().SetCompanyID(company).SetEmail(label + "@test").SetName("Reviewer").SetPasswordHash("hash").SetRole(label).SaveX(ctx)
		historyCheck(t, svc.AssignUser(ctx, actor, user.ID, role))
		cookie := sessionCookie(t, ctx, sessions, user.ID)
		for _, control := range []struct{ name, path, suffix string }{
			{"convert", estimatePath, "/convert"},
			{"revert", invoicePath, "/revert-to-estimate"},
		} {
			t.Run(label+"/"+control.name, func(t *testing.T) {
				link := fmt.Sprintf(`href="%s%s"`, control.path, control.suffix)
				assertContains(t, requestBody(t, web, cookie, "GET", control.path, 200), link)
			})
		}
		historyCheck(t, svc.AssignUser(ctx, actor, user.ID, withoutCreate))
		assertNotContains(t, requestBody(t, web, cookie, "GET", estimatePath, 200), estimatePath+"/convert")
		historyCheck(t, svc.AssignUser(ctx, actor, user.ID, viewer))
		assertNotContains(t, requestBody(t, web, cookie, "GET", estimatePath, 200), estimatePath+"/convert")
		assertNotContains(t, requestBody(t, web, cookie, "GET", invoicePath, 200), invoicePath+"/revert-to-estimate")
	}
}
