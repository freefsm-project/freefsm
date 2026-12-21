package handlers

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/freefsm-project/freefsm/internal/authorization"
)

func TestDashboardCompanyTimeHTTP(t *testing.T) {
	pool, client, router, sessions, company, admin := permissionHTTPFixture(t)
	ctx := context.Background()
	cookie := sessionCookie(t, ctx, sessions, admin)
	client.TimeEntry.Create().SetCompanyID(company).SetUserID(admin).SetClockIn(time.Now().Add(-time.Hour)).SaveX(ctx)
	if _, err := pool.Exec(ctx, `UPDATE company_settings SET timezone='Asia/Kathmandu'`); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/", "/dashboard/widgets/clock/refresh", "/dashboard/widgets/customers/refresh"} {
		body := requestBody(t, router, cookie, "GET", path, 200)
		assertContains(t, body, "Asia/Kathmandu")
		assertContains(t, body, "+05:45")
	}
}

func TestDashboardUnavailableCompanyTimeHTTP(t *testing.T) {
	pool, _, router, sessions, _, admin := permissionHTTPFixture(t)
	ctx := context.Background()
	cookie := sessionCookie(t, ctx, sessions, admin)
	get := func(t *testing.T, path string, status int) string {
		return requestBody(t, router, cookie, "GET", path, status)
	}
	exec := func(t *testing.T, sql string) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	const records = "/dashboard/records?metric=TotalCustomers&period=2025-05"
	for _, tc := range []struct{ name, breakSettings, restore string }{
		{"invalid timezone", `UPDATE company_settings SET timezone='Not/AZone'`, `UPDATE company_settings SET timezone='UTC'`},
		{"settings read error", `ALTER TABLE company_settings RENAME COLUMN timezone TO unavailable_zone`, `ALTER TABLE company_settings RENAME COLUMN unavailable_zone TO timezone`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			exec(t, tc.breakSettings)
			defer exec(t, tc.restore)
			for _, kind := range []string{"customers", "today_overview", "financial_summary", "assigned_work", "today_schedule"} {
				body := get(t, "/dashboard/widgets/"+kind+"/refresh", 200)
				assertContains(t, body, "Widget unavailable")
				assertContains(t, body, "Retry")
				assertNotContains(t, body, "Updated at")
				assertNotContains(t, body, "dashboard-metric")
			}
			assertContains(t, get(t, records, 503), "Retry")
			body := get(t, "/", 200)
			assertContains(t, body, "Widget unavailable")
			assertContains(t, body, "View Timesheets")
			assertContains(t, body, "New Customer")
			assertNotContains(t, body, "unavailable_zone")
		})
	}
	exec(t, `UPDATE company_settings SET timezone=''`)
	assertContains(t, get(t, "/dashboard/widgets/customers/refresh", 200), "0 new this month")
	assertContains(t, get(t, records, 200), "No matching records")
}

func TestDashboardRecordsAfterShrinkHTTP(t *testing.T) {
	pool, _, router, sessions, company, admin := permissionHTTPFixture(t)
	ctx := context.Background()
	cookie := sessionCookie(t, ctx, sessions, admin)
	if _, err := pool.Exec(ctx, `INSERT INTO customers(company_id, display_name, created_at)
		SELECT $1, 'Customer ' || n, '2025-05-15' FROM generate_series(1, 51) n`, company); err != nil {
		t.Fatal(err)
	}
	const records = "/dashboard/records?metric=TotalCustomers&period=2025-05"
	assertContains(t, requestBody(t, router, cookie, "GET", records+"&page=3", 200), "Page 3 of 3")
	for _, tc := range []struct {
		remove int
		want   string
	}{{1, "2"}, {25, "1"}} {
		if _, err := pool.Exec(ctx, `UPDATE customers SET deleted_at=now() WHERE id IN (SELECT id FROM customers WHERE company_id=$1 AND deleted_at IS NULL ORDER BY id LIMIT $2)`, company, tc.remove); err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest("GET", records+"&page=3", nil)
		req.AddCookie(cookie)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		loc, err := w.Result().Location()
		if err != nil || w.Code != 303 || loc.Path != "/dashboard/records" || loc.Query().Get("metric") != "TotalCustomers" || loc.Query().Get("period") != "2025-05" || loc.Query().Get("page") != tc.want {
			t.Fatalf("expected redirect to page %s with cohort intact, got %d %v (%v)", tc.want, w.Code, loc, err)
		}
		assertContains(t, requestBody(t, router, cookie, "GET", loc.RequestURI(), 200), "Customer ")
	}
}

func TestDashboardWidgetRefreshHTTP(t *testing.T) {
	pool, client, router, sessions, company, admin := permissionHTTPFixture(t)
	ctx := context.Background()
	cookie := sessionCookie(t, ctx, sessions, admin)
	const path = "/dashboard/widgets/customers/refresh"
	body := requestBody(t, router, cookie, "GET", path, 200)
	assertContains(t, body, "Updated at")
	assertContains(t, body, "0 new this month")
	assertNotContains(t, body, "View Jobs")
	client.Customer.Create().SetCompanyID(company).SetDisplayName("Created after refresh").SaveX(ctx)
	assertContains(t, requestBody(t, router, cookie, "GET", path, 200), "1 new this month")
	auth := authorization.New(pool)
	actor := authorization.Actor{UserID: admin}
	role, err := auth.SaveRole(ctx, actor, 0, "Jobs only dashboard", []authorization.Grant{{Permission: "job.view", Scope: authorization.All}})
	if err != nil {
		t.Fatal(err)
	}
	u := client.User.Create().SetCompanyID(company).SetEmail("dashboard105@test").SetName("Restricted").SetPasswordHash("hash").SetRole("admin").SaveX(ctx)
	if err := auth.AssignUser(ctx, actor, u.ID, role); err != nil {
		t.Fatal(err)
	}
	restricted := sessionCookie(t, ctx, sessions, u.ID)
	const records = "/dashboard/records?metric=TotalCustomers"
	assertContains(t, requestBody(t, router, cookie, "GET", records, 200), "Created after refresh")
	assertNotContains(t, requestBody(t, router, restricted, "GET", records, 403), "Created after refresh")
	requestBody(t, router, cookie, "GET", records+"&period=invalid", 400)
	assertNotContains(t, requestBody(t, router, restricted, "GET", path, 403), "new this month")
	for _, typ := range []string{"today_overview", "financial_summary", "quick_actions", "clock", "recent_activity"} {
		assertNotContains(t, requestBody(t, router, restricted, "GET", "/dashboard/widgets/"+typ+"/refresh", 403), "Updated at")
	}
	grants := []authorization.Grant{{Permission: "customer.view", Scope: authorization.All}, {Permission: "customer.create", Scope: authorization.All}}
	if _, err = auth.SaveRole(ctx, actor, role, "Customer actions", grants, 1); err != nil {
		t.Fatal(err)
	}
	restricted = sessionCookie(t, ctx, sessions, u.ID)
	actions := requestBody(t, router, restricted, "GET", "/dashboard/widgets/quick_actions/refresh", 200)
	assertContains(t, actions, "/customers/new")
	for _, denied := range []string{"/jobs/new", "/estimates/new", "/invoices/new"} {
		assertNotContains(t, actions, denied)
	}
	if _, err := pool.Exec(ctx, `ALTER TABLE time_entries RENAME TO unavailable_clock`); err != nil {
		t.Fatal(err)
	}
	failed := requestBody(t, router, cookie, "GET", "/", 200)
	assertContains(t, failed, "Widget unavailable")
	assertContains(t, failed, "Retry")
	assertContains(t, failed, "1 new this month")
	assertNotContains(t, failed, "Not clocked in")
	assertNotContains(t, failed, "time_entries")
}
