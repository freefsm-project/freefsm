package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/freefsm-project/freefsm/internal/config"
	"github.com/freefsm-project/freefsm/internal/services"
	"github.com/jackc/pgx/v5/pgxpool"
)

func setupAtomicityRequest(ctx context.Context, h *SetupHandler, email string) *httptest.ResponseRecorder {
	form := url.Values{
		"token": {"setup-secret"}, "name": {"Setup Admin"}, "email": {email},
		"password": {"Password1!"}, "confirm_password": {"Password1!"},
	}
	r := httptest.NewRequest(http.MethodPost, "/setup", strings.NewReader(form.Encode())).WithContext(ctx)
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func assertSetupAtomicityState(t *testing.T, pool *pgxpool.Pool, want int) {
	t.Helper()
	var users, audits, sessions int
	if err := pool.QueryRow(context.Background(), `SELECT
		(SELECT count(*) FROM users),
		(SELECT count(*) FROM authorization_audit),
		(SELECT count(*) FROM sessions WHERE revoked_at IS NULL)`).Scan(&users, &audits, &sessions); err != nil {
		t.Fatal(err)
	}
	if users != want || audits != want || sessions != want {
		t.Fatalf("users=%d audit=%d sessions=%d; want %d each", users, audits, sessions, want)
	}
	if want == 1 {
		var valid bool
		if err := pool.QueryRow(context.Background(), `SELECT EXISTS(
			SELECT 1 FROM users u JOIN authorization_roles r ON r.id=u.authorization_role_id
			JOIN authorization_audit a ON a.target_id=u.id AND a.actor_id=u.id AND a.role_id=r.id
			WHERE r.protected AND u.is_active AND a.channel='setup' AND a.action='user.create'
			AND a.target_type='user' AND a.outcome='success')`).Scan(&valid); err != nil || !valid {
			t.Fatalf("first Admin lacks matching protected setup audit: %v", err)
		}
	}
}

func TestSetupCompetingFirstAdminsCommitExactlyOnce(t *testing.T) {
	pool, client, _, _, _, _ := permissionHTTPFixture(t, false, true)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	h := NewSetupHandler(pool, services.NewSessionService(pool), services.NewUserService(client), services.NewCompanySettingsService(client), &config.Config{SetupToken: "setup-secret"})
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(context.Background())
	var blocker int32
	if err := tx.QueryRow(ctx, `SELECT pg_backend_pid() FROM pg_advisory_xact_lock(190019)`).Scan(&blocker); err != nil {
		t.Fatal(err)
	}
	results := make(chan *httptest.ResponseRecorder, 2)
	for _, email := range []string{"first@example.test", "second@example.test"} {
		go func(email string) { results <- setupAtomicityRequest(ctx, h, email) }(email)
	}
	// Both requests must reach the real setup transaction before either can win.
	// Observe fixture-specific wait edges rather than relying on launch timing.
	for {
		pids := authorityWaiterPIDs(t, ctx, pool, blocker, "SELECT pg_advisory_xact_lock(190019); LOCK TABLE users IN EXCLUSIVE MODE")
		if len(pids) == 2 {
			t.Logf("competing setup backends=%v blocked by=%d", pids, blocker)
			break
		}
		if ctx.Err() != nil {
			t.Fatal("both setup requests did not reach authority fence", ctx.Err())
		}
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	locations := map[string]int{}
	for range 2 {
		select {
		case w := <-results:
			if w.Code != http.StatusSeeOther {
				t.Fatalf("competing setup status=%d body=%s", w.Code, w.Body.String())
			}
			locations[w.Header().Get("Location")]++
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	if locations["/setup/company"] != 1 || locations["/login"] != 1 {
		t.Fatalf("expected one winner and one closed-bootstrap denial: %v", locations)
	}
	assertSetupAtomicityState(t, pool, 1)
	if needsSetup(ctx, pool) {
		t.Fatal("successful setup remained bootstrapable")
	}
}

func TestSetupAuditFailureRollsBackAndAllowsRetry(t *testing.T) {
	pool, client, _, _, _, _ := permissionHTTPFixture(t, false, true)
	ctx := context.Background()
	h := NewSetupHandler(pool, services.NewSessionService(pool), services.NewUserService(client), services.NewCompanySettingsService(client), &config.Config{SetupToken: "setup-secret"})
	if _, err := pool.Exec(ctx, `CREATE FUNCTION reject_setup_audit() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN RAISE EXCEPTION 'setup audit fixture failure'; END $$;
		CREATE TRIGGER reject_setup_audit BEFORE INSERT ON authorization_audit
		FOR EACH ROW EXECUTE FUNCTION reject_setup_audit()`); err != nil {
		t.Fatal(err)
	}
	w := setupAtomicityRequest(ctx, h, "retry@example.test")
	if w.Code != http.StatusInternalServerError || len(w.Result().Cookies()) != 0 {
		t.Fatalf("failed audit status=%d cookies=%v", w.Code, w.Result().Cookies())
	}
	assertSetupAtomicityState(t, pool, 0)
	if !needsSetup(ctx, pool) {
		t.Fatal("audit failure closed bootstrap")
	}
	if _, err := pool.Exec(ctx, `DROP TRIGGER reject_setup_audit ON authorization_audit; DROP FUNCTION reject_setup_audit()`); err != nil {
		t.Fatal(err)
	}
	w = setupAtomicityRequest(ctx, h, "retry@example.test")
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/setup/company" {
		t.Fatalf("retry status=%d location=%q", w.Code, w.Header().Get("Location"))
	}
	assertSetupAtomicityState(t, pool, 1)
	var token string
	for _, cookie := range w.Result().Cookies() {
		if cookie.Name == "session" {
			token = cookie.Value
		}
	}
	if _, err := services.NewSessionService(pool).Validate(ctx, token); err != nil {
		t.Fatalf("successful retry did not issue usable session: %v", err)
	}
}
