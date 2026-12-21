package services

import (
	"context"
	"time"

	"github.com/freefsm-project/freefsm/internal/authorization"
	"github.com/freefsm-project/freefsm/internal/ent"
	"github.com/jackc/pgx/v5"
)

// Each widget reads a single snapshot, including its current grants. Never
// return a partially populated widget on a query or authorization failure.
func (s *DashboardService) WidgetStats(ctx context.Context, widgetType string, companyID int64, loc *time.Location, cs *ent.CompanySettings) (DashboardStats, error) {
	out := DashboardStats{Links: make(map[string]string)}
	err := dashboardSnapshot(ctx, widgetType, companyID, func(tx pgx.Tx, p authorization.Principal) error {
		now := time.Now().In(loc)
		switch widgetType {
		case WidgetCustomers:
			return out.creationStats(ctx, tx, companyID, now, "TotalCustomers")
		case WidgetJobs:
			return out.creationStats(ctx, tx, companyID, now, "TotalJobs")
		case WidgetProjects:
			return out.creationStats(ctx, tx, companyID, now, "TotalProjects")
		case WidgetInvoices:
			return out.creationStats(ctx, tx, companyID, now, "TotalInvoices")
		case WidgetRecentActivity:
			for _, src := range []dashboardSource{dashboardSources["TotalJobs"], dashboardSources["TotalInvoices"], dashboardEstimates} {
				if err := out.recent(ctx, tx, p, src, loc, cs); err != nil {
					return err
				}
			}
			return nil
		case WidgetTodayOverview:
			period := dashboardPaymentPeriod(now)
			_, today, unknown, err := dashboardCash(ctx, tx, p, period)
			if err != nil {
				return err
			}
			cash := Money{minorUnits: today}
			out.PaymentsCollectedToday, out.PaymentsCollectedTodayExact = cash.MajorUnits(), cash.Format()
			out.NetPaymentsAttributionIncomplete = unknown
			return out.todayStats(ctx, tx, companyID, period)
		case WidgetFinancialSummary:
			month, _, unknown, err := dashboardCash(ctx, tx, p, dashboardPaymentPeriod(now))
			if err != nil {
				return err
			}
			cash := Money{minorUnits: month}
			out.RevenueMonth, out.RevenueMonthExact = cash.MajorUnits(), cash.Format()
			out.NetPaymentsAttributionIncomplete = unknown
			var outstanding, overdue Money
			err = dashboardReceivables(ctx, tx, p, now, func(row DashboardDrilldownRow, balance Money, late bool) error {
				if err := addMoney(&outstanding, balance); err != nil {
					return err
				}
				if late {
					out.InvoicesOverdue++
					return addMoney(&overdue, balance)
				}
				return nil
			})
			out.OutstandingReceivables, out.OutstandingReceivablesExact = outstanding.MajorUnits(), outstanding.Format()
			out.OverdueAmount, out.OverdueAmountExact = overdue.MajorUnits(), overdue.Format()
			out.Links["InvoicesOverdue"] = dashboardRecordsURL("OverdueReceivables", "")
			return err
		default:
			return authorization.ErrForbidden
		}
	})
	if err != nil {
		return DashboardStats{}, err
	}
	return out, nil
}

// Aggregate applications and allocations independently of the invoice join;
// one receipt can both pay an invoice and fund later applications.
const dashboardSettlementSQL = `
 SELECT invoice_id,sum(cents) AS settled FROM (
 SELECT a.invoice_id,a.amount_cents AS cents
 FROM payment_invoice_allocations a JOIN invoice_payments p ON p.id=a.payment_id
 WHERE p.company_id=$1 AND NOT EXISTS (
 SELECT 1 FROM settlement_reversals r WHERE r.company_id=$1 AND r.operation_type='payment' AND r.operation_id=p.id)
 UNION ALL
 SELECT a.invoice_id,a.amount_cents FROM credit_applications a
 WHERE a.company_id=$1 AND NOT EXISTS (
 SELECT 1 FROM settlement_reversals r WHERE r.company_id=$1 AND r.operation_type='credit_application' AND r.operation_id=a.id)
 ) entries GROUP BY invoice_id`

func dashboardReceivables(ctx context.Context, tx pgx.Tx, p authorization.Principal, now time.Time, visit func(DashboardDrilldownRow, Money, bool) error) error {
	rows, err := tx.Query(ctx, `SELECT i.id,coalesce(nullif(i.title,''),'Invoice #'||i.id),i.due_date,i.financial,i.line_items::text,i.tax_rate::text,coalesce(a.settled,0)
	FROM invoices i JOIN customers c ON c.id=i.customer_id AND c.company_id=i.company_id
	JOIN statuses st ON st.id=i.status_id AND st.company_id=i.company_id
	LEFT JOIN (`+dashboardSettlementSQL+`) a ON a.invoice_id=i.id
	WHERE i.company_id=$1 AND i.deleted_at IS NULL AND i.conversion_hidden_at IS NULL
	AND st.category_key IN ('invoice:sent','invoice:invoiced') AND (c.deleted_at IS NULL OR $2)
	ORDER BY i.due_date,i.id`,
		p.CompanyID, p.Allows("customer.archived.view", authorization.All))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var row DashboardDrilldownRow
		var due *time.Time
		var financial, lines, rate string
		var settled int64
		if err := rows.Scan(&row.ID, &row.Title, &due, &financial, &lines, &rate, &settled); err != nil {
			return err
		}
		totals, err := FinancialTotals(financial, lines, rate)
		if err != nil {
			return err
		}
		balance, err := totals.Total.Sub(Money{minorUnits: settled})
		if err != nil {
			return err
		}
		if balance.MinorUnits() <= 0 {
			continue
		}
		late := due != nil && IsCompanyDateOverdue(*due, now, now.Location())
		if err := visit(row, balance, late); err != nil {
			return err
		}
	}
	return rows.Err()
}

func dashboardSnapshot(ctx context.Context, widget string, companyID int64, fn func(pgx.Tx, authorization.Principal) error) error {
	req, ok := authorization.FromContext(ctx)
	if !ok || req.Service == nil || req.Actor.Channel == "api" {
		return authorization.ErrForbidden
	}
	permission := map[string]string{
		WidgetCustomers: "customer.view", WidgetJobs: "job.view", WidgetInvoices: "invoice.view",
		WidgetProjects: "project.view", WidgetRecentActivity: "job.view",
		WidgetTodayOverview: "customer.financial.view", WidgetFinancialSummary: "customer.financial.view",
	}[widget]
	if permission == "" {
		return authorization.ErrForbidden
	}
	return req.Service.WithinSnapshotPermission(ctx, req.Actor, permission, authorization.All, func(tx pgx.Tx, p authorization.Principal) error {
		if p.CompanyID != companyID || !dashboardWidgetAllowed(p, widget) {
			return authorization.ErrForbidden
		}
		return fn(tx, p)
	})
}

func (out *DashboardStats) recent(ctx context.Context, tx pgx.Tx, p authorization.Principal, src dashboardSource, loc *time.Location, cs *ent.CompanySettings) error {
	fields := ""
	if src.widget != WidgetJobs {
		fields = `,d.financial,d.line_items::text,d.tax_rate::text`
	}
	if src.widget == WidgetInvoices {
		fields += `,coalesce(st.name,'')`
	}
	rows, err := tx.Query(ctx, `SELECT d.id,`+src.name+`,d.created_at,
	coalesce((SELECT rc.display_name FROM customers rc WHERE rc.id=d.customer_id AND rc.company_id=d.company_id
	AND @customer AND (rc.deleted_at IS NULL OR @archived)),'')`+fields+src.population+`
	ORDER BY d.created_at DESC,d.id DESC LIMIT 5`, pgx.NamedArgs{"company": p.CompanyID,
		"customer": p.Allows("customer.view", authorization.All), "archived": p.Allows("customer.archived.view", authorization.All)})
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var created time.Time
		var title, customer, financial, lines, rate, status string
		dest := []any{&id, &title, &created, &customer}
		if src.widget != WidgetJobs {
			dest = append(dest, &financial, &lines, &rate)
		}
		if src.widget == WidgetInvoices {
			dest = append(dest, &status)
		}
		if err := rows.Scan(dest...); err != nil {
			return err
		}
		date := FormatCompanyDate(created, loc, cs)
		if src.widget == WidgetJobs {
			out.RecentJobs = append(out.RecentJobs, RecentJob{ID: id, DisplayName: title, Customer: customer, CreatedAt: date})
			continue
		}
		totals, err := FinancialTotals(financial, lines, rate)
		if err != nil {
			return err
		}
		if src.widget == WidgetInvoices {
			out.RecentInvoices = append(out.RecentInvoices, RecentInvoice{ID: id, Title: title, Customer: customer, CreatedAt: date, Status: status, Total: totals.Total.MajorUnits(), TotalExact: totals.Total.Format()})
		} else {
			out.RecentEstimates = append(out.RecentEstimates, RecentEstimate{ID: id, Title: title, Customer: customer, CreatedAt: date, Total: totals.Total.MajorUnits(), TotalExact: totals.Total.Format()})
		}
	}
	return rows.Err()
}

func (out *DashboardStats) todayStats(ctx context.Context, tx pgx.Tx, companyID int64, period dashboardPeriod) error {
	args := pgx.NamedArgs{"company": companyID, "start": period.todayStart, "end": period.tomorrowStart}
	for metric, dest := range map[string]*int{
		"CustomersCreatedToday": &out.CustomersCreatedToday, "NewJobsToday": &out.NewJobsToday,
		"NewInvoicesToday": &out.NewInvoicesToday, "NewQuotesToday": &out.NewQuotesToday,
		"JobsScheduledToday": &out.JobsScheduledToday, "JobsCompletedToday": &out.JobsCompletedToday,
	} {
		if err := tx.QueryRow(ctx, `SELECT count(*)`+dailySource(metric).population, args).Scan(dest); err != nil {
			return err
		}
		out.Links[metric] = dashboardRecordsURL(metric, period.todayStart.Format(time.DateOnly))
	}
	if out.JobsScheduledToday > 0 {
		out.JobsCompletedPercent = out.JobsCompletedToday * 100 / out.JobsScheduledToday
	}
	return nil
}

func dashboardRecordsURL(metric, period string) string {
	link := "/dashboard/records?metric=" + metric
	if period != "" {
		link += "&period=" + period
	}
	return link
}

func (out *DashboardStats) creationStats(ctx context.Context, tx pgx.Tx, companyID int64, now time.Time, metric string) error {
	starts := dashboardMonthStarts(now)
	counts := make([]dashboardMonthlyCounts, len(starts))
	src := dashboardSources[metric]
	totals := make(dashboardMonthlyCounts)
	// Use the same local midnight boundaries as the drilldowns. Buckets 0
	// and 13 still contribute to totals, but are outside the chart.
	bounds := append(starts, dashboardBoundary(now.Year(), now.Month()+1, 1, now.Location()))
	rows, err := tx.Query(ctx, `SELECT width_bucket(d.created_at, @bounds::timestamptz[]), `+src.segment+`, count(*)`+
		src.population+` GROUP BY 1,2`, pgx.NamedArgs{"company": companyID, "bounds": bounds, "today": now.Format(time.DateOnly)})
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var segment string
		var bucket, n int
		if err := rows.Scan(&bucket, &segment, &n); err != nil {
			return err
		}
		totals[segment] += n
		if bucket > 0 && bucket <= len(counts) {
			if counts[bucket-1] == nil {
				counts[bucket-1] = make(dashboardMonthlyCounts)
			}
			counts[bucket-1][segment] = n
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	bars := dashboardMonthlyBars(starts, counts, src.title+" created", src.order)
	for i := range bars {
		bars[i].URL = dashboardRecordsURL(metric, starts[i].Format("2006-01"))
	}
	out.Links[metric] = dashboardRecordsURL(metric, "")
	for key, subset := range dashboardSubsets {
		if subset.source == metric {
			out.Links[key] = dashboardRecordsURL(key, "")
		}
	}
	total := totals.total()
	switch src.widget {
	case WidgetCustomers:
		out.TotalCustomers, out.CustomerMonths = total, bars
		out.NewCustomersThisMonth = bars[11].Total
		out.Links["NewCustomersThisMonth"] = bars[11].URL
	case WidgetJobs:
		out.TotalJobs, out.JobMonths, out.JobsOverdue = total, bars, totals["overdue"]
	case WidgetProjects:
		out.TotalProjects, out.ProjectMonths = total, bars
		out.ProjectsActive, out.ProjectsCompleted = totals["active"], totals["completed"]
	case WidgetInvoices:
		out.TotalInvoices, out.InvoiceMonths = total, bars
		out.InvoicesPaid, out.InvoicesUnpaid, out.InvoicesOverdue = totals["paid"], totals["unpaid"]+totals["overdue"], totals["overdue"]
	}
	return nil
}
