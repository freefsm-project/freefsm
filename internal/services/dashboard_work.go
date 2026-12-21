package services

import (
	"context"
	"fmt"
	"time"

	"github.com/freefsm-project/freefsm/internal/authorization"
	"github.com/jackc/pgx/v5"
)

type DashboardWorkItem struct {
	ID                                                  int64
	Title, URL, Customer, Location, Status, When, Group string
	Assignees                                           []string
}

func (s *DashboardService) DashboardWork(ctx context.Context, u DashboardUser, loc *time.Location, widgetType string) ([]DashboardWorkItem, error) {
	req, ok := authorization.FromContext(ctx)
	if !ok || req.Service == nil || req.Actor.Channel == "api" {
		return nil, authorization.ErrForbidden
	}
	if widgetType != WidgetAssignedWork && widgetType != WidgetTodaySchedule {
		return nil, authorization.ErrForbidden
	}
	if loc == nil {
		loc = time.UTC
	}
	var items []DashboardWorkItem
	err := req.Service.WithinSnapshotPermission(ctx, req.Actor, "job.view", authorization.Assigned, func(tx pgx.Tx, p authorization.Principal) error {
		if p.UserID != u.ID || p.CompanyID != u.CompanyID {
			return authorization.ErrForbidden
		}
		start, end := dashboardDayBounds(time.Now().In(loc), loc)
		personal := widgetType == WidgetAssignedWork
		rows, err := tx.Query(ctx, dashboardWorkSQL, p.CompanyID, p.UserID, start.Format(time.DateOnly), start, end,
			personal, !personal && p.Allows("job.view", authorization.All),
			p.Allows("customer.view", authorization.All), p.Allows("customer.archived.view", authorization.All), p.Allows("customer.view", authorization.Context),
			p.Allows("location.view", authorization.All), p.Allows("location.archived.view", authorization.All), p.Allows("location.view", authorization.Context))
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var item DashboardWorkItem
			var category string
			var begins, ends *time.Time
			var overdue, scheduled, unscheduled bool
			if err := rows.Scan(&item.ID, &item.Title, &item.Customer, &item.Location, &item.Status, &category, &begins, &ends, &overdue, &scheduled, &unscheduled, &item.Assignees); err != nil {
				return err
			}
			switch category {
			case "job:completed":
				if item.Status != "Completed" {
					item.Status += " (Completed)"
				}
			case "job:canceled":
				if item.Status != "Canceled" {
					item.Status += " (Canceled)"
				}
			}
			switch {
			case scheduled:
				const layout = "Jan 2 15:04 MST"
				item.When = begins.In(loc).Format(layout) + " – " + ends.In(loc).Format(layout)
			case unscheduled:
				item.When = "Unscheduled"
			default:
				item.When = "Schedule needs repair"
			}
			if personal {
				switch {
				case overdue:
					item.Group = "Overdue"
				case unscheduled:
					item.Group = "Unscheduled"
				default:
					item.Group = "Today"
				}
			}
			item.URL = fmt.Sprintf("/jobs/%d", item.ID)
			items = append(items, item)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return items, nil
}

// Match authorization.workloadClassify: repair rows satisfy neither schedule state.
// Both work lists and the Overview gauge alias the underlying Jobs as d.
const dashboardScheduledSQL = `coalesce(d.start_time < d.end_time AND (
  (d.arrival_window_start IS NULL AND d.arrival_window_end IS NULL)
  OR d.start_time BETWEEN d.arrival_window_start AND d.arrival_window_end
),false)`

// Context grants apply only through this particular assignment, even when
// Job View is broad. Personal work gives overdue precedence to avoid duplicates.
const dashboardWorkSQL = `
WITH visible AS (
 SELECT d.*, mine.user_id IS NOT NULL AS assigned,
        coalesce(d.due_date<$3,false) AS overdue,
        d.start_time IS NULL AND d.end_time IS NULL
          AND d.arrival_window_start IS NULL AND d.arrival_window_end IS NULL AS unscheduled,
        ` + dashboardScheduledSQL + ` AS scheduled,
        d.start_time<$5 AND d.end_time>$4 AS overlaps_today
 FROM jobs d
 LEFT JOIN job_assignments mine ON mine.job_id=d.id AND mine.user_id=$2
 WHERE d.company_id=$1 AND d.deleted_at IS NULL AND ($7 OR mine.user_id IS NOT NULL)
)
SELECT j.id,j.job_type,coalesce(c.display_name,''),coalesce(l.title,''),
       coalesce(st.name,''),coalesce(st.category_key,''),j.start_time,j.end_time,j.overdue,j.scheduled,j.unscheduled,
       ARRAY(SELECT u.name || CASE WHEN u.is_active THEN '' ELSE ' (unavailable)' END
             FROM job_assignments a JOIN users u ON u.id=a.user_id AND u.company_id=j.company_id
             WHERE a.job_id=j.id ORDER BY u.id)
FROM visible j
LEFT JOIN statuses st ON st.id=j.status_id AND st.company_id=j.company_id
LEFT JOIN customers c ON c.id=j.customer_id AND c.company_id=j.company_id
 AND (($8 AND (c.deleted_at IS NULL OR $9)) OR ($10 AND j.assigned AND c.deleted_at IS NULL))
LEFT JOIN locations l ON l.id=j.location_id AND l.company_id=j.company_id
 AND l.object_type='customer' AND l.object_id=j.customer_id
 AND (($11 AND (l.deleted_at IS NULL OR $12)) OR ($13 AND j.assigned AND l.deleted_at IS NULL))
WHERE CASE WHEN $6 THEN coalesce(st.category_key,'') NOT IN ('job:completed','job:canceled')
 AND (j.overdue OR j.unscheduled OR (j.scheduled AND j.overlaps_today))
 ELSE j.scheduled AND j.overlaps_today END
ORDER BY ($6 AND j.overdue) DESC,j.start_time NULLS LAST,j.id`
