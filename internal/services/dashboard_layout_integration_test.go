package services_test

import (
	"context"
	"errors"
	"os"
	"slices"
	"testing"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/freefsm-project/freefsm/internal/authorization"
	"github.com/freefsm-project/freefsm/internal/database"
	"github.com/freefsm-project/freefsm/internal/ent"
	"github.com/freefsm-project/freefsm/internal/services"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
)

func TestDashboardLayoutRequiresActor(t *testing.T) {
	svc := services.NewDashboardService(nil)
	if svc.WidgetAllowed(context.Background(), services.WidgetTodaySchedule) || svc.WidgetAllowed(context.Background(), services.WidgetQuickActions) {
		t.Fatal("widgets authorized without an actor")
	}
	if _, err := svc.Widgets(context.Background(), services.DashboardUser{Role: "admin"}); !errors.Is(err, authorization.ErrForbidden) {
		t.Fatalf("missing dashboard principal: %v", err)
	}
	if err := svc.SaveCompanyDefaultWidgets(context.Background(), services.DashboardUser{Role: "admin"}); !errors.Is(err, authorization.ErrForbidden) {
		t.Fatalf("attempt to publish with legacy role: %v", err)
	}
	u := services.DashboardUser{ID: 1, CompanyID: 1, Role: "admin"}
	ctx := context.Background()
	if err := svc.AddWidget(ctx, u, "jobs"); !errors.Is(err, authorization.ErrForbidden) {
		t.Fatalf("anonymous add: %v", err)
	}
	if err := svc.RemoveWidget(ctx, u, 1); !errors.Is(err, authorization.ErrForbidden) {
		t.Fatalf("anonymous hide: %v", err)
	}
	if err := svc.ReorderWidget(ctx, u, 1, "down"); !errors.Is(err, authorization.ErrForbidden) {
		t.Fatalf("anonymous reorder: %v", err)
	}
	if err := svc.ResetWidgets(ctx, u); !errors.Is(err, authorization.ErrForbidden) {
		t.Fatalf("anonymous reset: %v", err)
	}
}

func dashboardLayoutFixture(t *testing.T) (*pgxpool.Pool, *ent.Client, int64, int64) {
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
	schema := "dashboard_layout_" + uuid.NewString()[:8]
	if _, err := root.Exec(ctx, `CREATE SCHEMA `+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = root.Exec(ctx, `DROP SCHEMA `+schema+` CASCADE`) })
	cfg := root.Config()
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := (&database.DB{Pool: pool}).Migrate(ctx, database.MigrationFS()); err != nil {
		t.Fatal(err)
	}
	client := ent.NewClient(ent.Driver(entsql.OpenDB(dialect.Postgres, stdlib.OpenDBFromPool(pool))))
	t.Cleanup(func() { _ = client.Close() })
	var company int64
	if err := pool.QueryRow(ctx, `SELECT id FROM companies LIMIT 1`).Scan(&company); err != nil {
		t.Fatal(err)
	}
	admin := client.User.Create().SetCompanyID(company).SetEmail("admin-layout@test").SetName("Admin").SetPasswordHash("$2a$10$abcdefghijklmnopqrstuu1234567890123456789012345678901").SetRole("admin").SaveX(ctx)
	return pool, client, company, admin.ID
}

func TestDashboardLayoutGrants(t *testing.T) {
	pool, client, company, admin := dashboardLayoutFixture(t)
	auth := authorization.New(pool)
	svc := services.NewDashboardService(client, pool)
	ctx := authorization.WithActor(context.Background(), auth, authorization.Actor{UserID: admin})
	u := services.DashboardUser{ID: admin, CompanyID: company, Role: "tech"}
	widgets, err := svc.Widgets(ctx, u)
	if err != nil {
		t.Fatal(err)
	}
	for _, typ := range []string{"clock", "customers", "jobs", "invoices", "projects", "today_overview", "recent_activity", "financial_summary", "assigned_work", "today_schedule", "quick_actions"} {
		if !slices.ContainsFunc(widgets, func(w services.DashboardWidgetView) bool { return w.Type == typ }) {
			t.Errorf("missing fallback widget %q", typ)
		}
	}
	role, err := auth.SaveRole(ctx, authorization.Actor{UserID: admin}, 0, "Assigned dashboard", []authorization.Grant{{Permission: "job.view", Scope: authorization.Assigned}})
	if err != nil {
		t.Fatal(err)
	}
	user := client.User.Create().SetCompanyID(company).SetEmail("assigned-dashboard@test").SetName("Assigned").SetPasswordHash("hash").SetRole("tech").SaveX(ctx)
	review, err := auth.Review(ctx, authorization.Actor{UserID: admin})
	if err != nil {
		t.Fatal(err)
	}
	if err := auth.AssignReviewedUser(ctx, authorization.Actor{UserID: admin}, user.ID, role, review.Snapshot); err != nil {
		t.Fatal(err)
	}
	ctx = authorization.WithActor(context.Background(), auth, authorization.Actor{UserID: user.ID})
	u = services.DashboardUser{ID: user.ID, CompanyID: company, Role: "admin"}
	widgets, err = svc.Widgets(ctx, u)
	if err != nil || len(widgets) != 2 || widgets[0].Type != "assigned_work" || widgets[1].Type != "today_schedule" {
		t.Fatalf("assigned fallback = %v, %v", widgets, err)
	}
	if err := svc.AddWidget(ctx, u, "financial_summary"); !errors.Is(err, authorization.ErrForbidden) {
		t.Fatalf("unauthorized widget: %v", err)
	}
	if err := svc.SaveCompanyDefaultWidgets(ctx, u); !errors.Is(err, authorization.ErrForbidden) {
		t.Fatalf("unsealed default: %v", err)
	}
	if err := svc.ResetWidgets(ctx, services.DashboardUser{ID: admin, CompanyID: company}); !errors.Is(err, authorization.ErrForbidden) {
		t.Fatalf("cross-user reset: %v", err)
	}
}

func TestDashboardLayoutRejectsAPIChannel(t *testing.T) {
	pool, client, company, admin := dashboardLayoutFixture(t)
	auth := authorization.New(pool)
	svc := services.NewDashboardService(client, pool)
	u := services.DashboardUser{ID: admin, CompanyID: company}
	ctx := authorization.WithActor(context.Background(), auth, authorization.Actor{UserID: admin, Channel: "api"})
	if svc.WidgetAllowed(ctx, services.WidgetCustomers) {
		t.Error("API actor has dashboard access")
	}
	denied := func(name string, err error) {
		t.Helper()
		if !errors.Is(err, authorization.ErrForbidden) {
			t.Errorf("API %s: %v, want forbidden", name, err)
		}
	}
	_, err := svc.Widgets(ctx, u)
	denied("read", err)
	_, err = svc.AvailableWidgets(ctx, u)
	denied("available", err)
	denied("publish", svc.SaveCompanyDefaultWidgets(ctx, u))
	denied("add", svc.AddWidget(ctx, u, "customers"))
	denied("hide", svc.RemoveWidget(ctx, u, -2))
	denied("reorder", svc.ReorderWidget(ctx, u, -1, "down"))
	denied("reset", svc.ResetWidgets(ctx, u))
	var layouts, widgets, audits int
	if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM dashboard_layouts),
		(SELECT count(*) FROM dashboard_widgets),
		(SELECT count(*) FROM authorization_audit WHERE target_type='dashboard_layout')`).Scan(&layouts, &widgets, &audits); err != nil {
		t.Fatal(err)
	}
	if layouts != 0 || widgets != 0 || audits != 0 {
		t.Fatalf("API left %d layouts, %d widgets, %d audits", layouts, widgets, audits)
	}
}

func TestDashboardLayoutPublicationAndPersonalEdits(t *testing.T) {
	pool, client, company, admin := dashboardLayoutFixture(t)
	auth := authorization.New(pool)
	svc := services.NewDashboardService(client, pool)
	ctx := context.Background()
	adminCtx := authorization.WithActor(ctx, auth, authorization.Actor{UserID: admin})
	owner := services.DashboardUser{ID: admin, CompanyID: company}
	role, err := auth.SaveRole(ctx, authorization.Actor{UserID: admin}, 0, "Dashboard reader", []authorization.Grant{
		{Permission: "customer.view", Scope: authorization.All},
		{Permission: "job.view", Scope: authorization.All},
	})
	if err != nil {
		t.Fatal(err)
	}
	user := client.User.Create().SetCompanyID(company).SetEmail("reader-layout@test").SetName("Reader").SetPasswordHash("hash").SetRole("dispatcher").SetAuthorizationRoleID(role).SaveX(ctx)
	readerCtx := authorization.WithActor(ctx, auth, authorization.Actor{UserID: user.ID})
	reader := services.DashboardUser{ID: user.ID, CompanyID: company}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	read := func(ctx context.Context, u services.DashboardUser) []services.DashboardWidgetView {
		t.Helper()
		widgets, err := svc.EditableWidgets(ctx, u)
		check(err)
		return widgets
	}
	selectWidget := func(widgets []services.DashboardWidgetView, typ string) int64 {
		t.Helper()
		for _, w := range widgets {
			if w.Type == typ {
				return w.ID
			}
		}
		t.Fatalf("missing %s in %v", typ, widgets)
		return 0
	}
	original := read(readerCtx, reader)
	check(svc.RemoveWidget(adminCtx, owner, selectWidget(read(adminCtx, owner), "customers")))
	start := make(chan struct{})
	results := make(chan error, 2)
	for range 2 {
		go func() {
			<-start
			results <- svc.SaveCompanyDefaultWidgets(adminCtx, owner)
		}()
	}
	close(start)
	for range 2 {
		check(<-results)
	}
	inherited := read(readerCtx, reader)
	if len(inherited) != len(original)-1 || slices.ContainsFunc(inherited, func(w services.DashboardWidgetView) bool { return w.Type == "customers" }) {
		t.Fatalf("reader did not inherit new default: %v", inherited)
	}
	check(svc.AddWidget(readerCtx, reader, "customers"))
	personal := read(readerCtx, reader)
	last := len(personal) - 1
	if personal[last].Type != "customers" {
		t.Fatal("restored widget was not appended")
	}
	check(svc.ReorderWidget(readerCtx, reader, personal[last].ID, "up"))
	personal = read(readerCtx, reader)
	if personal[last-1].Type != "customers" {
		t.Fatal("reorder did not persist")
	}
	if err := svc.RemoveWidget(adminCtx, owner, personal[last-1].ID); !errors.Is(err, authorization.ErrNotFound) {
		t.Fatalf("cross-user widget: %v", err)
	}
	check(svc.RemoveWidget(adminCtx, owner, selectWidget(read(adminCtx, owner), "jobs")))
	check(svc.SaveCompanyDefaultWidgets(adminCtx, owner))
	if !slices.Equal(read(readerCtx, reader), personal) {
		t.Fatal("publishing a default modified a personal layout")
	}
	_, err = pool.Exec(ctx, `ALTER TABLE authorization_audit ADD CONSTRAINT reject_layout_audit CHECK (target_type <> 'dashboard_layout') NOT VALID`)
	check(err)
	if err := svc.ResetWidgets(readerCtx, reader); err == nil {
		t.Fatal("reset acknowledged despite audit failure")
	}
	if !slices.Equal(read(readerCtx, reader), personal) {
		t.Fatal("failed reset lost personal layout")
	}
	_, err = pool.Exec(ctx, `ALTER TABLE authorization_audit DROP CONSTRAINT reject_layout_audit`)
	check(err)
	check(svc.ResetWidgets(readerCtx, reader))
	if widgets := read(readerCtx, reader); len(widgets) != len(original)-2 || slices.ContainsFunc(widgets, func(w services.DashboardWidgetView) bool { return w.Type == "customers" || w.Type == "jobs" }) {
		t.Fatalf("reset did not inherit latest default: %v", widgets)
	}
}
