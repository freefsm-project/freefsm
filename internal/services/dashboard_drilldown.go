package services

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/freefsm-project/freefsm/internal/authorization"
	"github.com/jackc/pgx/v5"
)

type DashboardDrilldown struct {
	Title string
	Total int
	Rows  []DashboardDrilldownRow
}

type DashboardDrilldownRow struct {
	ID         int64
	Title, URL string
}

var ErrDashboardFilter = errors.New("invalid dashboard filter")

// Only static SQL fragments reach the query; URL parameters select a known
// metric and bind its date range. No saved list filters apply here.
type dashboardSource struct {
	widget, title, name, population, segment string
	order                                    []string
}

var dashboardSources = map[string]dashboardSource{
	"TotalCustomers": {WidgetCustomers, "Customers", "d.display_name",
		` FROM customers d WHERE d.company_id=@company AND d.deleted_at IS NULL`,
		`'created'::text`, []string{"created"}},
	"TotalJobs": {WidgetJobs, "Jobs", `concat_ws(' — ',d.job_type,nullif(d.subtitle,''))`,
		` FROM jobs d LEFT JOIN statuses st ON st.id=d.status_id AND st.company_id=d.company_id
		WHERE d.company_id=@company AND d.deleted_at IS NULL`,
		`CASE WHEN d.due_date < @today::date AND coalesce(st.category_key,'') NOT IN ('job:completed','job:canceled')
		 THEN 'overdue' ELSE 'created' END`, []string{"created", "overdue"}},
	"TotalProjects": {WidgetProjects, "Projects", "d.name",
		` FROM projects d LEFT JOIN statuses st ON st.id=d.status_id AND st.company_id=d.company_id
		WHERE d.company_id=@company AND d.deleted_at IS NULL`,
		`CASE st.category_key WHEN 'project:in_progress' THEN 'active' WHEN 'project:completed' THEN 'completed' ELSE 'other' END`,
		[]string{"other", "active", "completed"}},
	"TotalInvoices": {WidgetInvoices, "Invoices", "d.title",
		` FROM invoices d JOIN customers c ON c.id=d.customer_id AND c.company_id=d.company_id
		LEFT JOIN invoice_effective_status es ON es.invoice_id=d.id AND es.company_id=d.company_id
		LEFT JOIN statuses st ON st.id=es.status_id AND st.company_id=d.company_id
		WHERE d.company_id=@company AND d.deleted_at IS NULL AND d.conversion_hidden_at IS NULL`,
		`CASE WHEN st.category_key='invoice:paid' THEN 'paid'
		 WHEN st.category_key IS NULL OR st.category_key IN ('invoice:draft','invoice:void') THEN 'other'
		 WHEN nullif(d.due_date,'0001-01-01'::date)<@today::date THEN 'overdue' ELSE 'unpaid' END`,
		[]string{"other", "paid", "unpaid", "overdue"}},
}

var dashboardSubsets = map[string]struct{ source, title, segments string }{
	"JobsOverdue":       {"TotalJobs", "Overdue Jobs", `('overdue')`},
	"ProjectsActive":    {"TotalProjects", "Active Projects", `('active')`},
	"ProjectsCompleted": {"TotalProjects", "Completed Projects", `('completed')`},
	"InvoicesPaid":      {"TotalInvoices", "Paid Invoices", `('paid')`},
	"InvoicesUnpaid":    {"TotalInvoices", "Unpaid Invoices", `('unpaid','overdue')`},
	"InvoicesOverdue":   {"TotalInvoices", "Overdue Invoices", `('overdue')`},
}

var dashboardDaily = map[string]string{
	"NewJobsToday": "TotalJobs", "NewInvoicesToday": "TotalInvoices",
	"CustomersCreatedToday": "TotalCustomers", "NewQuotesToday": "TotalEstimates",
	"JobsScheduledToday": "TotalJobs", "JobsCompletedToday": "TotalJobs",
}

var dashboardEstimates = dashboardSource{widget: "estimates", title: "Estimates", name: "d.title",
	population: ` FROM estimates d JOIN customers c ON c.id=d.customer_id AND c.company_id=d.company_id
	WHERE d.company_id=@company AND d.deleted_at IS NULL AND d.conversion_hidden_at IS NULL`}

func dailySource(metric string) dashboardSource {
	src := dashboardSources[dashboardDaily[metric]]
	if metric == "NewQuotesToday" {
		src = dashboardEstimates
	}
	switch metric {
	case "JobsScheduledToday", "JobsCompletedToday":
		src.population += ` AND ` + dashboardScheduledSQL + ` AND d.start_time < @end AND d.end_time > @start AND st.category_key IS DISTINCT FROM 'job:canceled'`
		src.title = "Scheduled Jobs"
		if metric == "JobsCompletedToday" {
			src.population += ` AND st.category_key='job:completed'`
			src.title = "Completed scheduled Jobs"
		}
	default:
		src.population += ` AND d.created_at >= @start AND d.created_at < @end`
		src.title += " created"
	}
	return src
}

func (s *DashboardService) Drilldown(ctx context.Context, metric, period string, page, perPage int, companyID int64, loc *time.Location) (DashboardDrilldown, error) {
	src, ok := dashboardSources[metric]
	_, daily := dashboardDaily[metric]
	if daily && period != "" {
		src, ok = dailySource(metric), true
	}
	if sub, found := dashboardSubsets[metric]; found && period == "" {
		src, ok = dashboardSources[sub.source]
		src.title = sub.title
		src.population += ` AND (` + src.segment + `) IN ` + sub.segments
	}
	if page < 1 || page > 100000000 || perPage < 1 || perPage > 250 {
		return DashboardDrilldown{}, ErrDashboardFilter
	}
	if metric == "OverdueReceivables" && period == "" {
		out := DashboardDrilldown{Title: "Overdue receivables"}
		offset := PaginationOffset(page, perPage)
		err := dashboardSnapshot(ctx, WidgetFinancialSummary, companyID, func(tx pgx.Tx, p authorization.Principal) error {
			return dashboardReceivables(ctx, tx, p, time.Now().In(loc), func(row DashboardDrilldownRow, _ Money, late bool) error {
				if late {
					if out.Total >= offset && len(out.Rows) < perPage {
						row.URL = fmt.Sprintf("/invoices/%d", row.ID)
						out.Rows = append(out.Rows, row)
					}
					out.Total++
				}
				return nil
			})
		})
		if err != nil {
			return DashboardDrilldown{}, err
		}
		return out, nil
	}
	if !ok {
		return DashboardDrilldown{}, ErrDashboardFilter
	}
	out := DashboardDrilldown{Title: src.title}
	args := pgx.NamedArgs{"company": companyID, "today": time.Now().In(loc).Format(time.DateOnly)}
	from := src.population
	if daily {
		date, err := time.Parse(time.DateOnly, period)
		if err != nil {
			return DashboardDrilldown{}, ErrDashboardFilter
		}
		args["start"], args["end"] = dashboardDayBounds(date, loc)
		out.Title += " on " + period
	} else if period != "" {
		month, err := time.Parse("2006-01", period)
		if err != nil {
			return DashboardDrilldown{}, ErrDashboardFilter
		}
		args["start"], args["end"] = dashboardMonthBounds(month, loc)
		from += ` AND d.created_at >= @start AND d.created_at < @end`
		out.Title += " created in " + month.Format("January 2006")
	}
	widget := src.widget
	if daily {
		widget = WidgetTodayOverview
	}
	err := dashboardSnapshot(ctx, widget, companyID, func(tx pgx.Tx, p authorization.Principal) error {
		if err := tx.QueryRow(ctx, `SELECT count(*)`+from, args).Scan(&out.Total); err != nil {
			return err
		}
		args["limit"], args["offset"] = perPage, PaginationOffset(page, perPage)
		rows, err := tx.Query(ctx, `SELECT d.id,`+src.name+from+` ORDER BY d.created_at DESC,d.id DESC LIMIT @limit OFFSET @offset`, args)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var row DashboardDrilldownRow
			if err := rows.Scan(&row.ID, &row.Title); err != nil {
				return err
			}
			row.URL = fmt.Sprintf("/%s/%d", src.widget, row.ID)
			if row.Title == "" {
				row.Title = fmt.Sprintf("#%d", row.ID)
			}
			out.Rows = append(out.Rows, row)
		}
		return rows.Err()
	})
	if err != nil {
		return DashboardDrilldown{}, err
	}
	return out, nil
}
