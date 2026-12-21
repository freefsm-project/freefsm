package handlers

import (
	"context"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/freefsm-project/freefsm/internal/authorization"
)

func TestDashboardLayoutSaveReceiptsHTTP(t *testing.T) {
	pool, _, router, sessions, _, admin := permissionHTTPFixture(t)
	ctx := context.Background()
	cookie := sessionCookie(t, ctx, sessions, admin)
	if _, err := pool.Exec(ctx, `CREATE FUNCTION interrupt_layout_completion() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN IF NEW.completed_at IS NOT NULL THEN RAISE EXCEPTION 'completion interrupted'; END IF; RETURN NEW; END $$;
		CREATE TRIGGER interrupt_layout_completion BEFORE UPDATE ON online_save_actions FOR EACH ROW EXECUTE FUNCTION interrupt_layout_completion()`); err != nil {
		t.Fatal(err)
	}
	first := func() string {
		t.Helper()
		form := requestBody(t, router, cookie, "GET", "/?edit_dashboard=1", 200)
		id := regexp.MustCompile(`name="widget_id" value="(-?[0-9]+)"`).FindStringSubmatch(form)
		if len(id) != 2 {
			t.Fatal("missing first widget ID")
		}
		return id[1]
	}
	saved := 0
	post := func(path string, values url.Values, action string) {
		t.Helper()
		id := newOperationKey()
		values.Set("save_action_id", id)
		itemPost(t, router, cookie, "/dashboard/widgets/"+path, values, 303)
		receipt := requestBody(t, router, cookie, "GET", "/save-actions/"+id, 200)
		if action == "" {
			assertContains(t, receipt, `"disposition":"completed"`)
			assertContains(t, receipt, `"committed_steps":0`)
		} else {
			saved++
			assertContains(t, receipt, `"disposition":"saved"`)
			assertContains(t, receipt, `"committed_steps":1`)
			assertContains(t, receipt, `"action":"dashboard.`+action+`"`)
		}
		itemPost(t, router, cookie, "/dashboard/widgets/"+path, values, 409)
		var audits int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM authorization_audit WHERE target_type='dashboard_layout'`).Scan(&audits); err != nil || audits != saved {
			t.Fatalf("after %s: %d audits, want %d: %v", path, audits, saved, err)
		}
	}
	clock := first()
	post("reorder", url.Values{"widget_id": {clock}, "direction": {"up"}}, "")
	post("add", url.Values{"widget_type": {"clock"}}, "")
	post("reset", url.Values{}, "")
	if first() != clock {
		t.Fatal("no-op created a personal layout")
	}
	post("reorder", url.Values{"widget_id": {clock}, "direction": {"down"}}, "reorder")
	post(first()+"/remove", url.Values{}, "hide")
	post("add", url.Values{"widget_type": {"customers"}}, "show")
	post("company-default", url.Values{}, "defaults")
	post("reset", url.Values{}, "reset")
	post("reset", url.Values{}, "")
	post("company-default", url.Values{}, "")
}

func TestDashboardLayoutCommitAuthorityHTTP(t *testing.T) {
	pool, client, router, sessions, company, admin := permissionHTTPFixture(t)
	ctx := context.Background()
	auth := authorization.New(pool)
	actor := authorization.Actor{UserID: admin}
	role, err := auth.SaveRole(ctx, actor, 0, "Dashboard Customer viewer", []authorization.Grant{{Permission: "customer.view", Scope: authorization.All}})
	if err != nil {
		t.Fatal(err)
	}
	viewer := client.User.Create().SetCompanyID(company).SetEmail("layout-http@test").SetName("Viewer").SetRole("admin").SetAuthorizationRoleID(role).SetPasswordHash("hash").SaveX(ctx)
	cookie := sessionCookie(t, ctx, sessions, viewer.ID)
	const edit = "/?edit_dashboard=1"
	form := requestBody(t, router, cookie, "GET", edit, 200)
	assertContains(t, form, `data-dashboard-widget="customers"`)
	remove := regexp.MustCompile(`action="(/dashboard/widgets/-?[0-9]+/remove)"`).FindStringSubmatch(form)
	if len(remove) != 2 {
		t.Fatal("missing hide control for inherited Customer widget")
	}
	expectStatus(t, router, cookie, "POST", "/dashboard/widgets/company-default", 403)
	if _, err = auth.SaveRole(ctx, actor, role, "Dashboard Customer viewer", nil, 1); err != nil {
		t.Fatal(err)
	}
	cookie = sessionCookie(t, ctx, sessions, viewer.ID)
	expectStatus(t, router, cookie, "POST", remove[1], 404)
	assertNotContains(t, requestBody(t, router, cookie, "GET", edit, 200), `data-dashboard-widget="customers"`)
	if _, err = auth.SaveRole(ctx, actor, role, "Dashboard Customer viewer", []authorization.Grant{{Permission: "customer.view", Scope: authorization.All}}, 2); err != nil {
		t.Fatal(err)
	}
	cookie = sessionCookie(t, ctx, sessions, viewer.ID)
	assertContains(t, requestBody(t, router, cookie, "GET", edit, 200), `data-dashboard-widget="customers"`)
	expectStatus(t, router, cookie, "POST", remove[1], 303)
	assertNotContains(t, requestBody(t, router, cookie, "GET", "/", 200), `data-dashboard-widget="customers"`)
	expectStatus(t, router, cookie, "POST", "/dashboard/widgets/reset", 303)
	assertContains(t, requestBody(t, router, cookie, "GET", "/", 200), `data-dashboard-widget="customers"`)
}

func TestDashboardQuickActionPrerequisitesHTTP(t *testing.T) {
	pool, client, router, sessions, company, admin := permissionHTTPFixture(t)
	ctx := context.Background()
	auth := authorization.New(pool)
	for _, tc := range []struct {
		name        string
		permissions []string
		links       []string
	}{
		{"No Customer View", []string{"job.view", "job.create", "invoice.view", "invoice.create", "estimate.view", "estimate.create", "pricing.view"}, nil},
		{"No Pricing", []string{"customer.view", "invoice.view", "invoice.create", "estimate.view", "estimate.create"}, nil},
		{"Usable Job", []string{"customer.view", "job.view", "job.create", "invoice.view", "invoice.create", "estimate.view", "estimate.create"}, []string{"jobs"}},
		{"Usable documents", []string{"customer.view", "invoice.view", "invoice.create", "estimate.view", "estimate.create", "pricing.view"}, []string{"invoices", "estimates"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var grants []authorization.Grant
			for _, permission := range tc.permissions {
				grants = append(grants, authorization.Grant{Permission: permission, Scope: authorization.All})
			}
			role, err := auth.SaveRole(ctx, authorization.Actor{UserID: admin}, 0, tc.name, grants)
			if err != nil {
				t.Fatal(err)
			}
			user := client.User.Create().SetCompanyID(company).SetEmail(strings.ReplaceAll(tc.name, " ", "-") + "@test").SetName(tc.name).SetRole("tech").SetAuthorizationRoleID(role).SetPasswordHash("hash").SaveX(ctx)
			cookie := sessionCookie(t, ctx, sessions, user.ID)
			const path = "/dashboard/widgets/quick_actions/refresh"
			if len(tc.links) == 0 {
				expectStatus(t, router, cookie, "GET", path, 403)
				assertNotContains(t, requestBody(t, router, cookie, "GET", "/", 200), `data-dashboard-widget="quick_actions"`)
				return
			}
			body := requestBody(t, router, cookie, "GET", path, 200)
			for _, domain := range []string{"customers", "jobs", "estimates", "invoices"} {
				if slices.Contains(tc.links, domain) {
					assertContains(t, body, "/"+domain+"/new")
				} else {
					assertNotContains(t, body, "/"+domain+"/new")
				}
			}
		})
	}
}
