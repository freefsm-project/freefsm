package services_test

import (
	"context"
	"errors"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/freefsm-project/freefsm/internal/authorization"
	"github.com/freefsm-project/freefsm/internal/database"
	"github.com/freefsm-project/freefsm/internal/services"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestDashboardWidgetStats(t *testing.T) {
	dsn := os.Getenv("FREEFSM_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set FREEFSM_TEST_DATABASE_URL for dashboard widgets")
	}
	ctx := context.Background()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	config, err := pgxpool.ParseConfig(dsn)
	check(err)
	schema := "dashboard_stats_" + uuid.NewString()[:8]
	config.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, config)
	check(err)
	defer pool.Close()
	exec := func(sql string, args ...any) {
		t.Helper()
		_, err := pool.Exec(ctx, sql, args...)
		check(err)
	}
	exec(`CREATE SCHEMA ` + schema)
	defer pool.Exec(ctx, `DROP SCHEMA `+schema+` CASCADE`)
	check((&database.DB{Pool: pool}).Migrate(ctx, database.MigrationFS()))
	var company, actor, customer int64
	check(pool.QueryRow(ctx, `SELECT id FROM companies LIMIT 1`).Scan(&company))
	check(pool.QueryRow(ctx, `INSERT INTO users(company_id,email,name,password_hash,role) VALUES($1,'stats@test','Stats','$2a$10$abcdefghijklmnopqrstuu1234567890123456789012345678901','admin') RETURNING id`, company).Scan(&actor))
	check(pool.QueryRow(ctx, `INSERT INTO customers(company_id,display_name) VALUES($1,'Visible') RETURNING id`, company).Scan(&customer))
	auth := authorization.New(pool)
	ctx = authorization.WithActor(ctx, auth, authorization.Actor{UserID: actor})
	svc := services.NewDashboardService(nil, pool)
	loc, err := time.LoadLocation("America/New_York")
	check(err)
	read := func(kind string) services.DashboardStats {
		t.Helper()
		stats, err := svc.WidgetStats(ctx, kind, company, loc, nil)
		check(err)
		return stats
	}
	if _, err := svc.WidgetStats(ctx, services.WidgetCustomers, company+1, loc, nil); !errors.Is(err, authorization.ErrForbidden) {
		t.Fatalf("wrong company: %v", err)
	}
	exec(`INSERT INTO customers(company_id,display_name,created_at,deleted_at) VALUES
	($1,'Older',now()-interval '2 years',NULL),($1,'Archived',now(),now())`, company)
	customers := read(services.WidgetCustomers)
	if customers.TotalCustomers != 2 || customers.NewCustomersThisMonth != 1 || len(customers.CustomerMonths) != 12 ||
		customers.CustomerMonths[0].Total != 0 || customers.CustomerMonths[11].Total != 1 ||
		customers.CustomerMonths[11].URL == "" || customers.Links["NewCustomersThisMonth"] != customers.CustomerMonths[11].URL {
		t.Fatalf("customer creation cohort: %+v", customers)
	}
	records := func(link string) services.DashboardDrilldown {
		t.Helper()
		u, err := url.Parse(link)
		check(err)
		if u.Path != "/dashboard/records" {
			t.Fatalf("unexpected URL %q", link)
		}
		page, err := svc.Drilldown(ctx, u.Query().Get("metric"), u.Query().Get("period"), 1, 1, company, loc)
		check(err)
		return page
	}
	if page := records(customers.CustomerMonths[11].URL); page.Total != 1 || len(page.Rows) != 1 || page.Rows[0].ID != customer {
		t.Fatalf("month records: %+v", page)
	}
	if page := records(customers.Links["TotalCustomers"]); page.Total != 2 || len(page.Rows) != 1 {
		t.Fatalf("total records: %+v", page)
	}
	now := time.Now().In(loc)
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	exec(`INSERT INTO jobs(company_id,customer_id,job_type,start_time,end_time,due_date,status_id)
		SELECT $1,$2,category,$3::timestamptz+begins,$3::timestamptz+ends,$4::date-1,
		(SELECT id FROM statuses WHERE company_id=$1 AND category_key=category LIMIT 1)
		FROM (VALUES ('job:completed','-1 hour'::interval,'1 hour'::interval),
		('job:new','1 hour','2 hours'),('job:canceled','3 hours','4 hours'),
		('job:completed','-2 hours','0 hours')) f(category,begins,ends)`, company, customer, day, day.Format(time.DateOnly))
	exec(`INSERT INTO projects(company_id,customer_id,name,status_id)
		SELECT $1,$2,category_key,min(id) FROM statuses WHERE company_id=$1 AND category_key IN ('project:in_progress','project:completed') GROUP BY category_key`, company, customer)
	exec(`INSERT INTO invoices(company_id,customer_id,title,invoice_date,due_date,status_id,created_at,conversion_hidden_at)
		SELECT $1,$2,category,'2001-01-01',$3::date+due,
		(SELECT id FROM statuses WHERE company_id=$1 AND category_key=category LIMIT 1),created,hidden
		FROM (VALUES ('invoice:sent',-1,now(),NULL::timestamptz),('invoice:draft',-1,now(),NULL),
		('invoice:void',-1,now(),NULL),('invoice:sent',0,now()-interval '2 years',NULL),
		('invoice:sent',-1,now(),now())) f(category,due,created,hidden)`, company, customer, day.Format(time.DateOnly))
	jobs := read(services.WidgetJobs)
	projects := read(services.WidgetProjects)
	invoices := read(services.WidgetInvoices)
	for _, tc := range []struct {
		stats     services.DashboardStats
		metric    string
		got, want int
	}{
		{jobs, "TotalJobs", jobs.TotalJobs, 4}, {jobs, "JobsOverdue", jobs.JobsOverdue, 1},
		{projects, "TotalProjects", projects.TotalProjects, 2}, {projects, "ProjectsActive", projects.ProjectsActive, 1}, {projects, "ProjectsCompleted", projects.ProjectsCompleted, 1},
		{invoices, "TotalInvoices", invoices.TotalInvoices, 4}, {invoices, "InvoicesUnpaid", invoices.InvoicesUnpaid, 2}, {invoices, "InvoicesOverdue", invoices.InvoicesOverdue, 1},
	} {
		if page := records(tc.stats.Links[tc.metric]); tc.got != tc.want || page.Total != tc.want {
			t.Fatalf("%s: got %d and %d linked, want %d", tc.metric, tc.got, page.Total, tc.want)
		}
	}
	if bar := invoices.InvoiceMonths[11]; bar.Total != 3 || records(bar.URL).Total != 3 {
		t.Fatalf("created invoices including draft and void: %+v", bar)
	}
	exec(`INSERT INTO estimates(company_id,customer_id,title) VALUES($1,$2,'Today')`, company, customer)
	overview := read(services.WidgetTodayOverview)
	if overview.NewInvoicesToday != 3 || overview.NewQuotesToday != 1 || overview.CustomersCreatedToday != 1 || overview.NewJobsToday != 4 ||
		overview.JobsScheduledToday != 2 || overview.JobsCompletedToday != 1 || overview.JobsCompletedPercent != 50 {
		t.Fatalf("creation and overlapping schedule: %+v", overview)
	}
	for metric, want := range map[string]int{"NewInvoicesToday": 3, "NewQuotesToday": 1, "CustomersCreatedToday": 1, "NewJobsToday": 4, "JobsScheduledToday": 2, "JobsCompletedToday": 1} {
		if page := records(overview.Links[metric]); page.Total != want {
			t.Fatalf("%s: got %+v", metric, page)
		}
	}
	exec(`INSERT INTO invoices(company_id,customer_id,title,due_date,status_id,line_items)
		SELECT $1,$2,category,$3::date+due,
		(SELECT id FROM statuses WHERE company_id=$1 AND category_key=category LIMIT 1),
		'[{"title":"Work","quantity":1,"unit_price":100.00}]'::jsonb
		FROM (VALUES ('invoice:sent',-1),('invoice:sent',0),('invoice:void',-2),('invoice:draft',-3)) f(category,due)`, company, customer, day.Format(time.DateOnly))
	payment, credit, refund := uuid.NewString(), uuid.NewString(), uuid.NewString()
	exec(`INSERT INTO invoice_payments(id,company_id,customer_id,amount_cents,method,received_date,actor_id) VALUES($1,$2,$3,10000,'cash','2001-01-01',$4)`, payment, company, customer, actor)
	exec(`INSERT INTO customer_credits(id,company_id,customer_id,source_payment_id,original_amount_cents,source_date) VALUES($1,$2,$3,$4,10000,'2001-01-01')`, credit, company, customer, payment)
	exec(`INSERT INTO credit_refunds(id,company_id,customer_id,amount_cents,method,effective_date,reason,actor_id) VALUES($1,$2,$3,2000,'cash','2001-01-02','fixture',$4)`, refund, company, customer, actor)
	exec(`INSERT INTO credit_refund_allocations(refund_id,credit_id,amount_cents) VALUES($1,$2,2000)`, refund, credit)
	reverse := func(kind, id string) {
		exec(`INSERT INTO settlement_reversals(id,company_id,operation_type,operation_id,reason,actor_id,effective_date) VALUES($1,$2,$3,$4,'fixture',$5,'2001-01-03')`, uuid.NewString(), company, kind, id, actor)
	}
	for _, want := range []string{"80.00", "100.00", "0.00"} {
		switch want {
		case "100.00":
			reverse("credit_refund", refund)
		case "0.00":
			reverse("payment", payment)
		}
		finance := read(services.WidgetFinancialSummary)
		overview := read(services.WidgetTodayOverview)
		if finance.OutstandingReceivablesExact != "200.00" || finance.OverdueAmountExact != "100.00" || finance.RevenueMonthExact != want || overview.PaymentsCollectedTodayExact != want {
			t.Fatalf("want cash %s: today %s, finance %+v", want, overview.PaymentsCollectedTodayExact, finance)
		}
		if finance.InvoicesOverdue != 1 || records(finance.Links["InvoicesOverdue"]).Total != 1 {
			t.Fatalf("financial overdue must exclude zero due invoices: %+v", finance)
		}
	}
	recent := read(services.WidgetRecentActivity)
	if len(recent.RecentInvoices) != 5 || recent.RecentInvoices[0].TotalExact != "100.00" || recent.RecentInvoices[0].Status == "" ||
		len(recent.RecentJobs) != 4 || recent.RecentJobs[0].Customer != "Visible" || len(recent.RecentEstimates) != 1 || recent.RecentEstimates[0].Title != "Today" {
		t.Fatalf("recent activity: %+v", recent)
	}
	// Repair rows still count as created Jobs, but not scheduled or completed work.
	exec(`INSERT INTO jobs(company_id,customer_id,job_type,status_id,start_time,end_time,arrival_window_start,arrival_window_end)
		SELECT $1,$2,title,(SELECT id FROM statuses WHERE company_id=$1 AND category_key=category LIMIT 1),
		$3::timestamptz+begins,$3::timestamptz+ends,$3::timestamptz+earliest,$3::timestamptz+latest
		FROM (VALUES
		('Reversed','job:completed','6 hours'::interval,'5 hours'::interval,NULL::interval,NULL::interval),
		('Outside window','job:new','7 hours','8 hours','5 hours','6 hours'),
		('Incomplete window','job:completed','9 hours','10 hours','8 hours',NULL)
		) f(title,category,begins,ends,earliest,latest)`, company, customer, day)
	overview = read(services.WidgetTodayOverview)
	if overview.NewJobsToday != 7 || overview.JobsScheduledToday != 2 || overview.JobsCompletedToday != 1 ||
		overview.JobsCompletedPercent != 50 || records(overview.Links["JobsScheduledToday"]).Total != 2 ||
		records(overview.Links["JobsCompletedToday"]).Total != 1 {
		t.Fatalf("repair schedules changed gauge or drilldowns: %+v", overview)
	}
	api := authorization.WithActor(ctx, auth, authorization.Actor{UserID: actor, Channel: "api"})
	if _, err := svc.WidgetStats(api, services.WidgetRecentActivity, company, loc, nil); !errors.Is(err, authorization.ErrForbidden) {
		t.Fatalf("API dashboard: %v", err)
	}
	exec(`ALTER TABLE estimates RENAME TO estimates_unavailable`)
	if _, err := svc.WidgetStats(ctx, services.WidgetRecentActivity, company, loc, nil); err == nil {
		t.Fatal("unavailable estimate query must fail the recent widget")
	}
	if read(services.WidgetCustomers).TotalCustomers != 2 {
		t.Fatal("unrelated customers unavailable")
	}
	santiago, err := time.LoadLocation("America/Santiago")
	check(err)
	exec(`INSERT INTO customers(company_id,display_name,created_at) VALUES
		($1,'Before gap','2026-09-06 03:59:59+00'),($1,'At gap','2026-09-06 04:00:00+00'),
		($1,'Last second','2026-09-07 02:59:59+00'),($1,'Following midnight','2026-09-07 03:00:00+00')`, company)
	page, err := svc.Drilldown(ctx, "CustomersCreatedToday", "2026-09-06", 1, 25, company, santiago)
	check(err)
	var included []string
	for _, row := range page.Rows {
		if row.ID > customer && row.Title != "Older" {
			included = append(included, row.Title)
		}
	}
	if len(included) != 2 || included[0] != "Last second" || included[1] != "At gap" {
		t.Fatalf("Santiago skipped midnight drilldown: %+v", page)
	}
}
