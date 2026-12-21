package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/freefsm-project/freefsm/internal/middleware"
	"github.com/justinas/nosurf"
)

func TestDashboardWidgetsPersistedBrowser(t *testing.T) {
	if os.Getenv("BROWSER_TESTS") != "1" {
		t.Skip("set BROWSER_TESTS=1")
	}
	pool, client, router, sessions, company, admin := permissionHTTPFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	client.TimeEntry.Create().SetCompanyID(company).SetUserID(admin).SetClockIn(time.Now().Add(-time.Hour)).SaveX(ctx)
	cookie := sessionCookie(t, ctx, sessions, admin)
	mux := http.NewServeMux()
	mux.Handle("/static/", http.StripPrefix("/static/", http.FileServer(http.Dir("../../cmd/freefsm/static"))))
	mux.HandleFunc("POST /__fixture/{change}", func(w http.ResponseWriter, r *http.Request) {
		var err error
		switch r.PathValue("change") {
		case "customer":
			_, err = pool.Exec(ctx, `WITH added AS (
                INSERT INTO customers(company_id, display_name) VALUES ($1, 'Newly visible Customer') RETURNING id
            ), scheduled AS (
                INSERT INTO jobs(company_id, customer_id, job_type, start_time, end_time, status_id)
                SELECT $1, added.id, 'Dashboard call', now(), now()+interval '1 hour',
                    (SELECT id FROM statuses WHERE company_id=$1 AND category_key='job:new' LIMIT 1)
                FROM added RETURNING id
            ) INSERT INTO job_assignments(job_id, user_id) SELECT id, $2 FROM scheduled`, company, admin)
		case "off":
			_, err = pool.Exec(ctx, `ALTER TABLE projects RENAME TO dashboard_unavailable`)
		case "on":
			_, err = pool.Exec(ctx, `ALTER TABLE dashboard_unavailable RENAME TO projects`)
		default:
			http.NotFound(w, r)
			return
		}
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		w.WriteHeader(204)
	})
	mux.Handle("/", nosurf.New(middleware.CSRFToken(router)))
	server := httptest.NewServer(mux)
	defer server.Close()
	out, err := exec.CommandContext(ctx, "node", "testdata/browser/dashboard-widgets.cjs", server.URL, cookie.Value).CombinedOutput()
	t.Logf("browser: %s", out)
	if err != nil {
		t.Fatal(err)
	}
}
