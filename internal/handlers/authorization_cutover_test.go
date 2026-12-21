package handlers

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"testing"

	"github.com/freefsm-project/freefsm/internal/authorization"
)

func TestInvoiceFinalizeIgnoresLegacyRoleHTTP(t *testing.T) {
	pool, client, web, sessions, company, admin := permissionHTTPFixture(t)
	ctx := context.Background()
	svc := authorization.New(pool)
	a := authorization.Actor{UserID: admin}
	c := client.Customer.Create().SetCompanyID(company).SetDisplayName("Owner").SaveX(ctx)
	fieldPost(t, web, sessionCookie(t, ctx, sessions, admin), "/invoices", url.Values{"customer_id": {fmt.Sprint(c.ID)}, "title": {"Reviewed draft"}, "line_items": {"[]"}, "tax_rate": {"0"}}, 303)
	path := fmt.Sprintf("/invoices/%d", client.Invoice.Query().OnlyIDX(ctx))
	user := client.User.Create().SetCompanyID(company).SetEmail("finalize@test").SetName("Reviewer").SetPasswordHash("hash").SetRole("tech").SaveX(ctx)
	grants := []authorization.Grant{{Permission: "invoice.view", Scope: authorization.All}, {Permission: "invoice.finalize", Scope: authorization.All}}
	role, err := svc.SaveRole(ctx, a, 0, "Reviewers", grants)
	historyCheck(t, err)
	historyCheck(t, svc.AssignUser(ctx, a, user.ID, role))
	cookie := sessionCookie(t, ctx, sessions, user.ID)
	assertContains(t, requestBody(t, web, cookie, "GET", path, 200), path+"/finalize")
	review := currentCommercialFormValues(t, web, cookie, path+"/finalize", nil)
	_, err = svc.SaveRole(ctx, a, role, "Readers", grants[:1], 1)
	historyCheck(t, err)
	fieldPost(t, web, cookie, path+"/finalize", review, 403)
	_, err = svc.SaveRole(ctx, a, role, "Renamed reviewers", grants, 2)
	historyCheck(t, err)
	fieldPost(t, web, cookie, path+"/finalize", nil, 303)
	assertNotContains(t, requestBody(t, web, cookie, "GET", path, 200), path+"/finalize")
}

func TestLegacyOccurrenceCommandsCannotBypassDispatchHTTP(t *testing.T) {
	_, client, web, sessions, company, admin := permissionHTTPFixture(t)
	ctx := context.Background()
	c := client.Customer.Create().SetCompanyID(company).SetDisplayName("Owner").SaveX(ctx)
	job := client.Job.Create().SetCompanyID(company).SetCustomerID(c.ID).SetJobType("Existing job").SaveX(ctx)
	path := fmt.Sprintf("/jobs/%d", job.ID)
	cookie := sessionCookie(t, ctx, sessions, admin)
	fieldPost(t, web, cookie, path+"/create-next-occurrence", nil, 403)
	fieldPost(t, web, cookie, path+"/cancel-next-occurrence", nil, 403)
	assertNotContains(t, requestBody(t, web, cookie, "GET", path, 200), "create-next-occurrence")
	assertNotContains(t, requestBody(t, web, cookie, "GET", path+"/edit?pending_next_occurrence=1", 200), "cancel-next-occurrence")
	if client.Job.Query().OnlyIDX(ctx) != job.ID {
		t.Fatal("legacy command changed Job identity")
	}
}

func TestCustomerInvoiceEditorIgnoresLegacyRoleHTTP(t *testing.T) {
	pool, client, web, sessions, company, admin := permissionHTTPFixture(t)
	ctx := context.Background()
	svc := authorization.New(pool)
	a := authorization.Actor{UserID: admin}
	c := client.Customer.Create().SetCompanyID(company).SetDisplayName("Customer invoice").SaveX(ctx)
	path := fmt.Sprintf("/customers/%d/create-invoice", c.ID)
	grants := []authorization.Grant{
		{Permission: "customer.view", Scope: authorization.All},
		{Permission: "job.view", Scope: authorization.All},
		{Permission: "pricing.view", Scope: authorization.All},
		{Permission: "invoice.view", Scope: authorization.All},
		{Permission: "invoice.create", Scope: authorization.All},
	}
	role, err := svc.SaveRole(ctx, a, 0, "Invoice preparers", grants)
	historyCheck(t, err)
	viewer, err := svc.SaveRole(ctx, a, 0, "Invoice readers", grants[:4])
	historyCheck(t, err)
	for _, label := range []string{"tech", "dispatcher"} {
		user := client.User.Create().SetCompanyID(company).SetEmail(label + "@test").SetName("Preparer").SetPasswordHash("hash").SetRole(label).SaveX(ctx)
		historyCheck(t, svc.AssignUser(ctx, a, user.ID, role))
		cookie := sessionCookie(t, ctx, sessions, user.ID)
		assertContains(t, requestBody(t, web, cookie, "GET", path, 200), "Customer invoice")
		historyCheck(t, svc.AssignUser(ctx, a, user.ID, viewer))
		expectStatus(t, web, cookie, "GET", path, 403)
	}
}

func TestProjectOptionsIgnoreLegacyRoleHTTP(t *testing.T) {
	pool, client, web, sessions, company, admin := permissionHTTPFixture(t)
	ctx := context.Background()
	svc := authorization.New(pool)
	a := authorization.Actor{UserID: admin}
	c := client.Customer.Create().SetCompanyID(company).SetDisplayName("Owner").SaveX(ctx)
	client.Project.Create().SetCompanyID(company).SetCustomerID(c.ID).SetName("Selectable project").SaveX(ctx)
	path := fmt.Sprintf("/customers/%d/projects/options", c.ID)
	grants := []authorization.Grant{{Permission: "customer.view", Scope: authorization.All}, {Permission: "project.view", Scope: authorization.All}}
	role, err := svc.SaveRole(ctx, a, 0, "Project readers", grants)
	historyCheck(t, err)
	var cookies []*http.Cookie
	for _, label := range []string{"tech", "dispatcher"} {
		user := client.User.Create().SetCompanyID(company).SetEmail(label + "@test").SetName("Reader").SetPasswordHash("hash").SetRole(label).SaveX(ctx)
		historyCheck(t, svc.AssignUser(ctx, a, user.ID, role))
		cookie := sessionCookie(t, ctx, sessions, user.ID)
		cookies = append(cookies, cookie)
		assertContains(t, requestBody(t, web, cookie, "GET", path, 200), "Selectable project")
	}
	_, err = svc.SaveRole(ctx, a, role, "Customer only", grants[:1], 1)
	historyCheck(t, err)
	for _, cookie := range cookies {
		expectStatus(t, web, cookie, "GET", path, 403)
	}
}

func TestProjectArchiveDiscoveryIgnoresLegacyRoleHTTP(t *testing.T) {
	pool, client, web, sessions, company, admin := permissionHTTPFixture(t)
	ctx := context.Background()
	svc := authorization.New(pool)
	a := authorization.Actor{UserID: admin}
	c := client.Customer.Create().SetCompanyID(company).SetDisplayName("Owner").SaveX(ctx)
	project := client.Project.Create().SetCompanyID(company).SetCustomerID(c.ID).SetName("Visible project").SaveX(ctx)
	path := fmt.Sprintf("/projects/%d/delete", project.ID)
	user := client.User.Create().SetCompanyID(company).SetEmail("archiver@test").SetName("Archiver").SetPasswordHash("hash").SetRole("tech").SaveX(ctx)
	grants := []authorization.Grant{{Permission: "project.view", Scope: authorization.All}, {Permission: "project.archive", Scope: authorization.All}}
	role, err := svc.SaveRole(ctx, a, 0, "Archivists", grants)
	historyCheck(t, err)
	historyCheck(t, svc.AssignUser(ctx, a, user.ID, role))
	cookie := sessionCookie(t, ctx, sessions, user.ID)
	assertContains(t, requestBody(t, web, cookie, "GET", "/projects", 200), path)
	_, err = svc.SaveRole(ctx, a, role, "Readers", grants[:1], 1)
	historyCheck(t, err)
	assertNotContains(t, requestBody(t, web, cookie, "GET", "/projects", 200), path)
	fieldPost(t, web, cookie, path, nil, 403)
}

func TestCustomerEditorTagActionsIgnoreLegacyRoleHTTP(t *testing.T) {
	pool, client, web, sessions, company, admin := permissionHTTPFixture(t)
	ctx := context.Background()
	svc := authorization.New(pool)
	a := authorization.Actor{UserID: admin}
	c := client.Customer.Create().SetCompanyID(company).SetDisplayName("Owner").SaveX(ctx)
	tag := client.Tag.Create().SetCompanyID(company).SetName("Attachable").SaveX(ctx)
	path := fmt.Sprintf("/customers/%d", c.ID)
	user := client.User.Create().SetCompanyID(company).SetEmail("tagger@test").SetName("Tagger").SetPasswordHash("hash").SetRole("tech").SaveX(ctx)
	grants := []authorization.Grant{{Permission: "customer.view", Scope: authorization.All}, {Permission: "customer.edit", Scope: authorization.All}, {Permission: "tag.attach", Scope: authorization.All}}
	role, err := svc.SaveRole(ctx, a, 0, "Taggers", grants)
	historyCheck(t, err)
	historyCheck(t, svc.AssignUser(ctx, a, user.ID, role))
	cookie := sessionCookie(t, ctx, sessions, user.ID)
	assertContains(t, requestBody(t, web, cookie, "GET", path+"/edit", 200), "Attachable")
	tagPath := fmt.Sprintf("%s/tags/%d", path, tag.ID)
	expectStatus(t, web, cookie, "POST", tagPath+"/attach", 200)
	assertNotContains(t, requestBody(t, web, cookie, "GET", path+"/edit", 200), tagPath+"/detach")
	expectStatus(t, web, cookie, "POST", tagPath+"/detach", 403)
}
