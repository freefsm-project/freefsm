package services

import (
	"context"
	"time"

	"github.com/freefsm-project/freefsm/internal/authorization"
	"github.com/freefsm-project/freefsm/internal/ent"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	DashboardScopeUser           = "user"
	DashboardScopeCompanyDefault = "company_default"

	WidgetClock            = "clock"
	WidgetCustomers        = "customers"
	WidgetJobs             = "jobs"
	WidgetInvoices         = "invoices"
	WidgetProjects         = "projects"
	WidgetTodayOverview    = "today_overview"
	WidgetRecentActivity   = "recent_activity"
	WidgetFinancialSummary = "financial_summary"
	WidgetAssignedWork     = "assigned_work"
	WidgetTodaySchedule    = "today_schedule"
	WidgetQuickActions     = "quick_actions"
)

type DashboardUser struct {
	ID        int64
	Role      string
	CompanyID int64
}

type DashboardWidgetDefinition struct {
	Type        string
	Title       string
	Description string
}

type DashboardWidgetView struct {
	ID         int64
	Type       string
	Title      string
	Position   int
	Hidden     bool
	Persisted  bool
	Definition DashboardWidgetDefinition
}

type DashboardStats struct {
	Links map[string]string
	// NetPaymentsAttributionIncomplete means undated cash events are excluded
	// from today's and this month's Net Payments and need a visible notice.
	NetPaymentsAttributionIncomplete                                   bool
	TotalCustomers                                                     int
	NewCustomersThisMonth                                              int
	CustomerMonths                                                     []DashboardMonthlyBar
	NewJobsToday                                                       int
	NewQuotesToday                                                     int
	NewInvoicesToday                                                   int
	PaymentsCollectedToday                                             float64
	PaymentsCollectedTodayExact                                        string
	CustomersCreatedToday                                              int
	JobsCompletedToday                                                 int
	JobsScheduledToday                                                 int
	JobsCompletedPercent                                               int
	TotalJobs                                                          int
	JobsOverdue                                                        int
	JobMonths                                                          []DashboardMonthlyBar
	TotalEstimates                                                     int
	TotalInvoices                                                      int
	InvoicesPaid                                                       int
	InvoicesUnpaid                                                     int
	InvoicesOverdue                                                    int
	InvoiceMonths                                                      []DashboardMonthlyBar
	TotalProjects                                                      int
	ProjectsActive                                                     int
	ProjectsCompleted                                                  int
	ProjectMonths                                                      []DashboardMonthlyBar
	RevenueMonth                                                       float64
	OutstandingReceivables                                             float64
	OverdueAmount                                                      float64
	RevenueMonthExact, OutstandingReceivablesExact, OverdueAmountExact string
	RecentJobs                                                         []RecentJob
	RecentInvoices                                                     []RecentInvoice
	RecentEstimates                                                    []RecentEstimate
}

type DashboardMonthlyBar struct {
	URL      string
	Label    string
	Title    string
	Total    int
	Segments []DashboardMonthlySegment
}

type DashboardMonthlySegment struct {
	Label        string
	Count        int
	PercentOfMax int
	CSSClass     string
}

type RecentJob struct {
	ID          int64
	DisplayName string
	Customer    string
	CreatedAt   string
}

type RecentInvoice struct {
	ID         int64
	Title      string
	Customer   string
	Total      float64
	TotalExact string
	Status     string
	CreatedAt  string
}

type RecentEstimate struct {
	ID         int64
	Title      string
	Customer   string
	Total      float64
	TotalExact string
	CreatedAt  string
}

type DashboardService struct {
	client *ent.Client
	db     *pgxpool.Pool
}

func NewDashboardService(client *ent.Client, pools ...*pgxpool.Pool) *DashboardService {
	s := &DashboardService{client: client}
	if len(pools) > 0 {
		s.db = pools[0]
	}
	return s
}

func dashboardRequest(ctx context.Context) (authorization.Request, bool) {
	req, ok := authorization.FromContext(ctx)
	return req, ok && req.Service != nil && req.Actor.Channel != "api"
}

func (s *DashboardService) WidgetAllowed(ctx context.Context, widgetType string) bool {
	req, ok := dashboardRequest(ctx)
	if !ok {
		return false
	}
	if p, cached := authorization.NavigationPrincipal(ctx); cached && p.UserID == req.Actor.UserID {
		return dashboardWidgetAllowed(p, widgetType)
	}
	p, err := req.Service.Principal(ctx, req.Actor)
	return err == nil && dashboardWidgetAllowed(p, widgetType)
}

func dashboardWidgetAllowed(p authorization.Principal, widgetType string) bool {
	all := func(permission string) bool { return p.Allows(permission, authorization.All) }
	switch widgetType {
	case WidgetClock:
		return p.Allows("time.clock_in", authorization.Own) || p.Allows("time.clock_out", authorization.Own)
	case WidgetAssignedWork, WidgetTodaySchedule:
		return p.Allows("job.view", authorization.Assigned)
	case WidgetQuickActions:
		return len(DashboardQuickActions(p)) != 0
	case WidgetCustomers:
		return all("customer.view")
	case WidgetJobs:
		return all("job.view")
	case WidgetInvoices:
		return all("invoice.view")
	case WidgetProjects:
		return all("project.view")
	case WidgetTodayOverview:
		return dashboardWidgetAllowed(p, WidgetRecentActivity) && dashboardWidgetAllowed(p, WidgetFinancialSummary)
	case WidgetRecentActivity:
		return all("job.view") && all("estimate.view") && all("invoice.view") && all("pricing.view")
	case WidgetFinancialSummary:
		return all("customer.view") && all("customer.financial.view") && all("invoice.view") && all("pricing.view") && all("settlement.view")
	default:
		return false
	}
}

// DashboardQuickActions lists creation destinations usable without a selected
// Job. Assigned-only document grants cannot authorize these standalone forms.
func DashboardQuickActions(p authorization.Principal) []string {
	if !p.Allows("customer.view", authorization.All) {
		return nil
	}
	var actions []string
	for _, kind := range []string{"customer", "job", "estimate", "invoice"} {
		if (kind == "estimate" || kind == "invoice") && !p.Allows("pricing.view", authorization.All) {
			continue
		}
		if p.Allows(kind+".create", authorization.All) {
			actions = append(actions, kind)
		}
	}
	return actions
}

func (s *DashboardService) widgetDefinition(widgetType string) (DashboardWidgetDefinition, bool) {
	for _, def := range s.allWidgetDefinitions() {
		if def.Type == widgetType {
			return def, true
		}
	}
	return DashboardWidgetDefinition{}, false
}

func (s *DashboardService) allWidgetDefinitions() []DashboardWidgetDefinition {
	return []DashboardWidgetDefinition{
		{Type: WidgetClock, Title: "Time Clock", Description: "Clock in/out and timesheet shortcut"},
		{Type: WidgetCustomers, Title: "Customers", Description: "Customer count and monthly growth"},
		{Type: WidgetJobs, Title: "Jobs", Description: "Job count and overdue status"},
		{Type: WidgetInvoices, Title: "Invoices", Description: "Invoice count and payment status"},
		{Type: WidgetProjects, Title: "Projects", Description: "Project count and status split"},
		{Type: WidgetTodayOverview, Title: "Overview - Today", Description: "Today's Jobs, Estimates, Invoices, Customers, payments and completion"},
		{Type: WidgetRecentActivity, Title: "Recent Activity", Description: "Recent jobs, invoices, and estimates"},
		{Type: WidgetFinancialSummary, Title: "Financial Summary", Description: "Net payments and receivables"},
		{Type: WidgetAssignedWork, Title: "Assigned Work", Description: "Overdue, today's and unscheduled assigned Jobs"},
		{Type: WidgetTodaySchedule, Title: "Today's Schedule", Description: "Jobs scheduled for today"},
		{Type: WidgetQuickActions, Title: "Quick Actions", Description: "Shortcuts to create records"},
	}
}

type dashboardMonthlyCounts map[string]int

func (counts dashboardMonthlyCounts) total() int {
	var total int
	for _, n := range counts {
		total += n
	}
	return total
}

// Resolve each civil boundary independently: a midnight gap starts at the
// transition and a repeated midnight starts at its first occurrence. Start
// before every possible IANA offset and inspect each actual zone interval.
func dashboardBoundary(year int, month time.Month, day int, loc *time.Location) time.Time {
	civil := time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
	cursor := civil.Add(-24 * time.Hour).In(loc)
	for {
		_, offset := cursor.Zone()
		midnight := civil.Add(-time.Duration(offset) * time.Second)
		if !midnight.After(cursor) {
			return cursor
		}
		_, end := cursor.ZoneBounds()
		if end.IsZero() || !end.After(cursor) || midnight.Before(end) {
			return midnight.In(loc)
		}
		cursor = end
	}
}

func dashboardMonthStarts(now time.Time) []time.Time {
	starts := make([]time.Time, 12)
	for i := range starts {
		starts[i] = dashboardBoundary(now.Year(), now.Month()+time.Month(i-11), 1, now.Location())
	}
	return starts
}

func dashboardDayBounds(date time.Time, loc *time.Location) (time.Time, time.Time) {
	y, m, d := date.Date()
	return dashboardBoundary(y, m, d, loc), dashboardBoundary(y, m, d+1, loc)
}

func dashboardMonthBounds(date time.Time, loc *time.Location) (time.Time, time.Time) {
	y, m, _ := date.Date()
	return dashboardBoundary(y, m, 1, loc), dashboardBoundary(y, m+1, 1, loc)
}

func dashboardMonthlyBars(starts []time.Time, counts []dashboardMonthlyCounts, title string, segmentOrder []string) []DashboardMonthlyBar {
	maxTotal := 0
	for _, c := range counts {
		total := c.total()
		if total > maxTotal {
			maxTotal = total
		}
	}

	bars := make([]DashboardMonthlyBar, len(starts))
	for i, start := range starts {
		c := counts[i]
		bar := DashboardMonthlyBar{
			Label: start.Format("Jan"),
			Title: title + " in " + start.Format("Jan 2006"),
			Total: c.total(),
		}
		for _, name := range segmentOrder {
			segment := dashboardMonthlySegment(name, c, maxTotal)
			if segment.Count > 0 {
				bar.Segments = append(bar.Segments, segment)
			}
		}
		bars[i] = bar
	}
	return bars
}

func dashboardMonthlySegment(name string, counts dashboardMonthlyCounts, maxTotal int) DashboardMonthlySegment {
	segment := DashboardMonthlySegment{Label: name, Count: counts[name]}
	switch name {
	case "created", "other":
		segment.CSSClass = "dashboard-monthly-segment-neutral"
	case "overdue":
		segment.CSSClass = "dashboard-monthly-segment-red"
	case "unpaid", "active":
		segment.CSSClass = "dashboard-monthly-segment-yellow"
	case "paid", "completed":
		segment.CSSClass = "dashboard-monthly-segment-green"
	}
	if segment.Count > 0 && maxTotal > 0 {
		segment.PercentOfMax = segment.Count * 100 / maxTotal
		if segment.PercentOfMax == 0 {
			segment.PercentOfMax = 1
		}
	}
	return segment
}

func (s *DashboardService) invoiceSubtotal(i *ent.Invoice) float64 {
	totals, err := FinancialTotals(i.Financial, i.LineItems, i.TaxRate)
	if err != nil {
		return 0
	}
	return totals.Subtotal.MajorUnits()
}

func (s *DashboardService) invoiceTotal(i *ent.Invoice) float64 {
	totals, err := FinancialTotals(i.Financial, i.LineItems, i.TaxRate)
	if err != nil {
		return 0
	}
	return totals.Total.MajorUnits()
}

type dashboardPeriod struct {
	monthStart, nextMonthStart, todayStart, tomorrowStart time.Time
}

func dashboardPaymentPeriod(now time.Time) dashboardPeriod {
	var period dashboardPeriod
	period.monthStart, period.nextMonthStart = dashboardMonthBounds(now, now.Location())
	period.todayStart, period.tomorrowStart = dashboardDayBounds(now, now.Location())
	return period
}

func (s *DashboardService) paymentTotals(ctx context.Context, companyID int64, period dashboardPeriod) (int64, int64, bool, error) {
	var month, today int64
	var unknown bool
	err := dashboardSnapshot(ctx, WidgetFinancialSummary, companyID, func(tx pgx.Tx, p authorization.Principal) error {
		var err error
		month, today, unknown, err = dashboardCash(ctx, tx, p, period)
		return err
	})
	if err != nil {
		return 0, 0, false, err
	}
	return month, today, unknown, nil
}

func dashboardCash(ctx context.Context, tx pgx.Tx, p authorization.Principal, period dashboardPeriod) (int64, int64, bool, error) {
	var monthCents, todayCents int64
	var unknown bool
	// Reuse the core event relation, applying the dashboard's authorized
	// Customer population equally to dated totals and undated attribution.
	err := tx.QueryRow(ctx, `WITH events AS (`+recordedCashEventsSQL+`)
		 SELECT coalesce(sum(e.net_cents) FILTER (WHERE e.recorded_at >= $2 AND e.recorded_at < $3),0),
		 coalesce(sum(e.net_cents) FILTER (WHERE e.recorded_at >= $4 AND e.recorded_at < $5),0),
		 coalesce(bool_or(e.recorded_at IS NULL),false)
		 FROM events e JOIN customers c ON c.id=e.customer_id AND c.company_id=e.company_id
		 WHERE e.company_id=$1 AND (c.deleted_at IS NULL OR $6)`, p.CompanyID, period.monthStart, period.nextMonthStart, period.todayStart, period.tomorrowStart, p.Allows("customer.archived.view", authorization.All)).Scan(&monthCents, &todayCents, &unknown)
	return monthCents, todayCents, unknown, err
}

func (s *DashboardService) invoiceSettledTotals(ctx context.Context, companyID int64) (map[int64]int64, error) {
	rows, err := s.db.Query(ctx, dashboardSettlementSQL, companyID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	totals := make(map[int64]int64)
	for rows.Next() {
		var invoiceID, cents int64
		if err := rows.Scan(&invoiceID, &cents); err != nil {
			return nil, err
		}
		totals[invoiceID] = cents
	}
	return totals, rows.Err()
}

func (s *DashboardService) estimateTotal(e *ent.Estimate) float64 {
	totals, err := FinancialTotals(e.Financial, e.LineItems, e.TaxRate)
	if err != nil {
		return 0
	}
	return totals.Total.MajorUnits()
}
