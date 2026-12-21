package services_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/freefsm-project/freefsm/internal/authorization"
	"github.com/freefsm-project/freefsm/internal/database"
	"github.com/freefsm-project/freefsm/internal/services"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestDashboardWork(t *testing.T) {
	dsn := os.Getenv("FREEFSM_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set FREEFSM_TEST_DATABASE_URL for dashboard work integration tests")
	}
	ctx := context.Background()
	root, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	schema := "dashboard_work_" + uuid.NewString()[:8]
	if _, err := root.Exec(ctx, `CREATE SCHEMA `+schema); err != nil {
		t.Fatal(err)
	}
	defer root.Exec(ctx, `DROP SCHEMA `+schema+` CASCADE`)
	config := root.Config()
	config.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := (&database.DB{Pool: pool}).Migrate(ctx, database.MigrationFS()); err != nil {
		t.Fatal(err)
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	var user services.DashboardUser
	if err := pool.QueryRow(ctx, `INSERT INTO users(company_id,email,name,password_hash,role)
		SELECT id,'work@test','Alex','$2a$10$abcdefghijklmnopqrstuu1234567890123456789012345678901','admin'
		FROM companies LIMIT 1 RETURNING id,company_id`).Scan(&user.ID, &user.CompanyID); err != nil {
		t.Fatal(err)
	}
	auth := authorization.New(pool)
	ctx = authorization.WithActor(ctx, auth, authorization.Actor{UserID: user.ID})
	svc := services.NewDashboardService(nil, pool)
	loc, err := time.LoadLocation("Pacific/Kiritimati")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().In(loc)
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	exec(`INSERT INTO customers(id,company_id,display_name) VALUES(1,$1,'Workshop')`, user.CompanyID)
	exec(`INSERT INTO jobs(id,company_id,customer_id,job_type,start_time,end_time,due_date,status_id)
		SELECT n,$1,1,title,$2::timestamptz + begins,$2::timestamptz + ends,$3::date + due,
		(SELECT id FROM statuses WHERE category_key=category LIMIT 1)
		FROM (VALUES
		(1,'Backlog',NULL::interval,NULL::interval,NULL::int,'job:new'),
		(2,'Overnight','-1 hour','1 hour',0,'job:new'),
		(3,'Late','25 hours','26 hours',-1,'job:new'),
		(4,'Tomorrow','24 hours','25 hours',0,'job:new'),
		(5,'Yesterday','-2 hours','0 hours',NULL,'job:new'),
		(6,'Done','4 hours','5 hours',-1,'job:completed'),
		(7,'Cancelled','3 hours','4 hours',NULL,'job:canceled'),
		(8,'Unassigned','2 hours','3 hours',NULL,'job:new')
		) AS fixtures(n,title,begins,ends,due,category)`, user.CompanyID, start, start.Format(time.DateOnly))
	exec(`INSERT INTO job_assignments(job_id,user_id) SELECT id,$1 FROM jobs WHERE id<>8`, user.ID)
	t.Run("API actors cannot read either dashboard list", func(t *testing.T) {
		api := authorization.WithActor(ctx, auth, authorization.Actor{UserID: user.ID, Channel: "api"})
		for _, widget := range []string{services.WidgetAssignedWork, services.WidgetTodaySchedule} {
			rows, err := svc.DashboardWork(api, user, loc, widget)
			if !errors.Is(err, authorization.ErrForbidden) || len(rows) != 0 {
				t.Errorf("%s: API returned %d rows, error %v", widget, len(rows), err)
			}
		}
	})
	items, err := svc.DashboardWork(ctx, user, loc, services.WidgetAssignedWork)
	if err != nil || len(items) != 3 {
		t.Fatalf("personal active work: %+v, %v", items, err)
	}
	for i, want := range []struct{ title, group string }{{"Late", "Overdue"}, {"Overnight", "Today"}, {"Backlog", "Unscheduled"}} {
		item := items[i]
		if item.Title != want.title || item.Group != want.group || item.URL != fmt.Sprintf("/jobs/%d", item.ID) {
			t.Errorf("work item %d: %+v", i, item)
		}
	}
	exec(`INSERT INTO locations(id,company_id,object_type,object_id,title) VALUES(1,$1,'customer',1,'Depot')`, user.CompanyID)
	exec(`UPDATE jobs SET location_id=1`)
	exec(`UPDATE statuses SET name='Signed off' WHERE category_key='job:completed'`)
	tech := services.DashboardUser{CompanyID: user.CompanyID, Role: "admin"}
	if err := pool.QueryRow(ctx, `INSERT INTO users(company_id,email,name,password_hash,role,authorization_role_id)
		VALUES($1,'tech@test','Bea','hash','tech',3) RETURNING id`, user.CompanyID).Scan(&tech.ID); err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO job_assignments(job_id,user_id) VALUES(2,$1)`, tech.ID)
	items, err = svc.DashboardWork(ctx, user, loc, services.WidgetTodaySchedule)
	if err != nil || len(items) != 4 || items[0].ID != 2 || items[1].ID != 8 || items[2].ID != 7 || items[3].ID != 6 {
		t.Fatalf("chronological schedule: %+v, %v", items, err)
	}
	if items[0].When == "" || !slices.Equal(items[0].Assignees, []string{"Alex", "Bea"}) || len(items[1].Assignees) != 0 || items[2].Status != "Canceled" || items[3].Status != "Signed off (Completed)" {
		t.Fatalf("schedule detail: %+v", items)
	}
	if _, err := svc.DashboardWork(ctx, tech, loc, services.WidgetTodaySchedule); !errors.Is(err, authorization.ErrForbidden) {
		t.Fatalf("different actor: %v", err)
	}
	t.Run("schedule repair is neither scheduled nor unscheduled", func(t *testing.T) {
		exec(`INSERT INTO jobs(id,company_id,customer_id,job_type,start_time,end_time,arrival_window_start,arrival_window_end,due_date)
			SELECT n,$1,1,title,$2::timestamptz + begins,$2::timestamptz + ends,
				$2::timestamptz + window_start,$2::timestamptz + window_end,$3::date + due
			FROM (VALUES
				(9,'End only',NULL::interval,'1 hour'::interval,NULL::interval,NULL::interval,NULL::int),
				(10,'Window only',NULL,NULL,'1 hour','2 hours',NULL),
				(11,'Reversed','3 hours','2 hours',NULL,NULL,NULL),
				(12,'Partial window','4 hours','5 hours','3 hours',NULL,NULL),
				(13,'Outside window','5 hours','6 hours','3 hours','4 hours',-1),
				(14,'Valid boundary','6 hours','7 hours','5 hours','6 hours',NULL)
			) AS fixtures(n,title,begins,ends,window_start,window_end,due)`, user.CompanyID, start, start.Format(time.DateOnly))
		exec(`INSERT INTO job_assignments(job_id,user_id) SELECT id,$1 FROM jobs WHERE id>=9`, user.ID)
		for _, widget := range []string{services.WidgetAssignedWork, services.WidgetTodaySchedule} {
			rows, err := svc.DashboardWork(ctx, user, loc, widget)
			if err != nil {
				t.Fatal(err)
			}
			var ids []int64
			for _, row := range rows {
				if row.ID >= 9 {
					ids = append(ids, row.ID)
				}
				if row.ID == 13 && (row.Group != "Overdue" || row.When != "Schedule needs repair") {
					t.Errorf("overdue repair: %+v", row)
				}
			}
			want := []int64{14}
			if widget == services.WidgetAssignedWork {
				want = []int64{13, 14}
			}
			if !slices.Equal(ids, want) {
				t.Errorf("%s: got %v, want %v", widget, ids, want)
			}
		}
	})
	ctx = authorization.WithActor(ctx, auth, authorization.Actor{UserID: tech.ID})
	items, err = svc.DashboardWork(ctx, tech, loc, services.WidgetTodaySchedule)
	if err != nil || len(items) != 1 || items[0].Customer != "Workshop" || items[0].Location != "Depot" {
		t.Fatalf("assigned context: %+v, %v", items, err)
	}
	exec(`DELETE FROM authorization_grants WHERE role_id=3 AND permission='location.view'`)
	items, err = svc.DashboardWork(ctx, tech, loc, services.WidgetTodaySchedule)
	if err != nil || len(items) != 1 || items[0].Customer != "Workshop" || items[0].Location != "" {
		t.Fatalf("location revoked: %+v, %v", items, err)
	}
	exec(`DELETE FROM job_assignments WHERE user_id=$1`, tech.ID)
	items, err = svc.DashboardWork(ctx, tech, loc, services.WidgetTodaySchedule)
	if err != nil || len(items) != 0 {
		t.Fatalf("assignment revoked: %+v, %v", items, err)
	}
}
