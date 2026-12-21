package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/freefsm-project/freefsm/internal/authorization"
	"github.com/freefsm-project/freefsm/internal/middleware"
	"github.com/justinas/nosurf"
)

func TestDashboardRefreshRecoveryPersistedBrowser(t *testing.T) {
	if os.Getenv("BROWSER_TESTS") != "1" {
		t.Skip("set BROWSER_TESTS=1")
	}
	pool, client, router, sessions, company, admin := permissionHTTPFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cookie := sessionCookie(t, ctx, sessions, admin)
	auth := authorization.New(pool)
	actor := authorization.Actor{UserID: admin}
	role, err := auth.SaveRole(ctx, actor, 0, "Refresh access", []authorization.Grant{
		{Permission: "customer.view", Scope: authorization.All},
		{Permission: "job.view", Scope: authorization.All},
	})
	if err != nil {
		t.Fatal(err)
	}
	user := client.User.Create().SetCompanyID(company).SetEmail("refresh@test").SetName("Refresh").SetPasswordHash("hash").SetRole("admin").SaveX(ctx)
	if err := auth.AssignUser(ctx, actor, user.ID, role); err != nil {
		t.Fatal(err)
	}
	restricted := sessionCookie(t, ctx, sessions, user.ID)
	mux := http.NewServeMux()
	mux.HandleFunc("POST /__fixture/revoke", func(w http.ResponseWriter, r *http.Request) {
		if _, err := auth.SaveRole(ctx, actor, role, "Refresh access", []authorization.Grant{{Permission: "job.view", Scope: authorization.All}}, 1); err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.Handle("/static/", http.StripPrefix("/static/", http.FileServer(http.Dir("../../cmd/freefsm/static"))))
	app := nosurf.New(middleware.CSRFToken(router))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			// Lose the response only after the real mutation has completed.
			result := httptest.NewRecorder()
			app.ServeHTTP(result, r)
			if result.Code != http.StatusSeeOther {
				t.Errorf("POST %s: unexpected status %d", r.URL.Path, result.Code)
			}
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		app.ServeHTTP(w, r)
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	out, err := exec.CommandContext(ctx, "node", "testdata/browser/dashboard-refresh-recovery.cjs", server.URL, cookie.Value, restricted.Value).CombinedOutput()
	t.Logf("browser: %s", out)
	if err != nil {
		t.Fatal(err)
	}
}
