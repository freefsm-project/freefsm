package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	apiv1 "github.com/freefsm-project/freefsm/internal/api/v1"
	"github.com/freefsm-project/freefsm/internal/backup"
	"github.com/freefsm-project/freefsm/internal/config"
	"github.com/freefsm-project/freefsm/internal/credentials"
	"github.com/freefsm-project/freefsm/internal/database"
	"github.com/freefsm-project/freefsm/internal/emailpolicy"
	"github.com/freefsm-project/freefsm/internal/ent"
	"github.com/freefsm-project/freefsm/internal/instancecontrol"
	"github.com/freefsm-project/freefsm/internal/middleware"
	"github.com/freefsm-project/freefsm/internal/services"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/justinas/nosurf"
	"golang.org/x/crypto/bcrypt"
)

// This test uses only uniquely named disposable databases/NO-CREATEDB roles in
// the explicitly supplied disposable cluster. It exercises real sessions, CSRF,
// bcrypt, migrations, native PostgreSQL tools and the handler/engine boundary.
func TestBackupHTTPRoundTrip(t *testing.T) {
	for _, scenario := range []string{"development", "development-different-identity", "development-schema-mismatch", "release-mismatch", "development-to-release", "release-to-development"} {
		t.Run(scenario, func(t *testing.T) { backupHTTPRoundTrip(t, scenario) })
	}
}

func TestBackupInitialResponseLossReconcilesRealEngineHTTP(t *testing.T) {
	backupHTTPRoundTrip(t, "guarded-initiation")
}

// Source archives retain a password encrypted with a previous key. The
// destination retains its own active key and a separately supplied source key.
const sourceBackupKey = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
const destinationBackupKey = "AQAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="

func backupSMTPFixture(t *testing.T, instance int) string {
	t.Helper()
	key := sourceBackupKey
	if instance != 0 {
		key = destinationBackupKey
	}
	t.Setenv("FREEFSM_CREDENTIAL_KEYS", key)
	value, err := credentials.Seal(fmt.Sprintf("smtp-%d", instance))
	if err != nil {
		t.Fatal("could not encrypt backup fixture")
	}
	return value
}

func backupHTTPRoundTrip(t *testing.T, scenario string) {
	dsn := os.Getenv("FREEFSM_BACKUP_TEST_ADMIN_URL")
	if dsn == "" {
		t.Skip("FREEFSM_BACKUP_TEST_ADMIN_URL disposable cluster required")
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx)
	type fixture struct {
		router            http.Handler
		manager           *backup.Manager
		managerConfig     backup.Config
		control           *instancecontrol.Control
		client            *ent.Client
		pool              *pgxpool.Pool
		sessions          *services.SessionService
		web, mobile, csrf string
		cookie            *http.Cookie
		uploads           string
	}
	var instances []*fixture
	for i := 0; i < 2; i++ {
		name := fmt.Sprintf("backup_http_%d_%d", time.Now().UnixNano(), i)
		ident := pgx.Identifier{name}.Sanitize()
		if _, err := admin.Exec(ctx, "CREATE ROLE "+ident+" LOGIN NOCREATEDB NOSUPERUSER"); err != nil {
			t.Fatal(err)
		}
		if _, err := admin.Exec(ctx, "CREATE DATABASE "+ident+" OWNER "+ident+" TEMPLATE template0 ENCODING 'UTF8'"); err != nil {
			t.Fatal(err)
		}
		defer func() {
			_, _ = admin.Exec(ctx, "DROP DATABASE "+ident+" WITH (FORCE)")
			_, _ = admin.Exec(ctx, "DROP ROLE "+ident)
		}()
		u, err := url.Parse(dsn)
		if err != nil {
			t.Fatal(err)
		}
		u.User, u.Path = url.User(name), "/"+name
		root := t.TempDir()
		f := &fixture{uploads: filepath.Join(root, "uploads")}
		f.control, err = instancecontrol.New(filepath.Join(root, "state"))
		if err != nil {
			t.Fatal(err)
		}
		db, err := database.Connect(ctx, u.String())
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		f.pool = db.Pool
		kind, version, commit := backup.BuildDevelopment, config.Version, config.Commit
		if scenario == "release-mismatch" || (scenario == "development-to-release" && i == 1) || (scenario == "release-to-development" && i == 0) {
			kind, version, commit = backup.BuildRelease, fmt.Sprintf("v1.2.%d", i), "abcdef1234567"
		}
		if scenario == "development-different-identity" && i == 1 {
			version, commit = "v1.2.3-42-gabcdef-dirty", "abcdef1234567"
		}
		managerConfig := backup.Config{DSN: u.String(), UploadDir: f.uploads, StateDir: f.control.StateDir(), BuildKind: kind, Version: version, Commit: commit, Control: f.control, ResetConnections: db.Pool.Reset}
		if scenario == "guarded-initiation" {
			destinationDSN := u.String()
			managerConfig.ActivitySink = func(ctx context.Context, event backup.ActivityEvent) error {
				return services.WriteBackupActivity(ctx, destinationDSN, event)
			}
		}
		f.manager, err = backup.New(managerConfig)
		if err != nil {
			t.Fatal(err)
		}
		defer f.manager.Shutdown()
		f.managerConfig = managerConfig
		startup, err := f.manager.BeginStartup(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer startup.Close()
		if err := os.MkdirAll(f.uploads, 0700); err != nil {
			t.Fatal(err)
		}
		if err := db.Migrate(ctx, database.MigrationFS()); err != nil {
			t.Fatal(err)
		}
		importFixtureEmailPolicy(t, f.pool, f.control, f.manager)
		if err := startup.Finish(ctx); err != nil {
			t.Fatal(err)
		}
		pgcfg, err := pgx.ParseConfig(u.String())
		if err != nil {
			t.Fatal(err)
		}
		pgcfg.DefaultQueryExecMode = pgx.QueryExecModeExec
		pgcfg.StatementCacheCapacity, pgcfg.DescriptionCacheCapacity = 0, 0
		f.client = ent.NewClient(ent.Driver(entsql.OpenDB(dialect.Postgres, stdlib.OpenDB(*pgcfg))))
		defer f.client.Close()
		var company int64
		if err := db.Pool.QueryRow(ctx, "INSERT INTO companies(name,slug) VALUES($1,$2) RETURNING id", name, name).Scan(&company); err != nil {
			t.Fatal(err)
		}
		hash, err := bcrypt.GenerateFromPassword([]byte(fmt.Sprintf("account-%d", i)), bcrypt.MinCost)
		if err != nil {
			t.Fatal(err)
		}
		actor := f.client.User.Create().SetCompanyID(company).SetName(name).SetEmail(name + "@example.test").SetRole("admin").SetIsActive(true).SetPasswordHash(string(hash)).SaveX(ctx)
		logo := filepath.Join(f.uploads, "logo.png")
		if err := os.WriteFile(logo, []byte(fmt.Sprintf("source-bytes-%d", i)), 0600); err != nil {
			t.Fatal(err)
		}
		settings := f.client.CompanySettings.Query().FirstX(ctx)
		f.client.CompanySettings.UpdateOne(settings).SetCompanyID(company).SetBusinessName(fmt.Sprintf("Instance %d", i)).SetSMTPPassword(backupSMTPFixture(t, i)).SetInvoiceLogoPath(logo).SaveX(ctx)
		f.sessions = services.NewSessionService(db.Pool)
		f.web, err = f.sessions.Create(ctx, actor.ID)
		if err != nil {
			t.Fatal(err)
		}
		f.mobile, err = f.sessions.CreateMobile(ctx, actor.ID, "fixture")
		if err != nil {
			t.Fatal(err)
		}
		f.router = NewBackupRouter(f.pool, f.manager, f.control, services.NewUserService(f.client), services.NewCompanySettingsService(f.client), f.sessions, "", backupTestActivityHandler(f.client))
		r := httptest.NewRequest("GET", "/settings/backup", nil)
		r.AddCookie(&http.Cookie{Name: "session", Value: f.web})
		w := httptest.NewRecorder()
		f.router.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("page %d: %s", w.Code, w.Body)
		}
		for _, cookie := range w.Result().Cookies() {
			if cookie.Name == "csrf_token" {
				f.cookie = cookie
			}
		}
		match := regexp.MustCompile(`data-csrf="([^"]+)"`).FindStringSubmatch(w.Body.String())
		if len(match) != 2 || f.cookie == nil {
			t.Fatal("missing CSRF page token")
		}
		f.csrf = html.UnescapeString(match[1])
		instances = append(instances, f)
	}
	t.Setenv("FREEFSM_CREDENTIAL_KEYS", destinationBackupKey+","+sourceBackupKey)
	if scenario == "guarded-initiation-browser" {
		runBackupInitiationBrowser(t, instances[0].router, instances[0].web)
		return
	}
	lostInitial := map[*fixture]map[string]bool{}
	request := func(f *fixture, action string, body io.Reader, raw bool, authenticated bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/settings/backup/"+action, body)
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		r.AddCookie(f.cookie)
		r.Header.Set("X-CSRF-Token", f.csrf)
		if scenario == "guarded-initiation" {
			if action == "create" {
				r.Header.Set("X-Backup-Action", strings.Repeat("a", 64))
			}
			if action == "upload" {
				r.Header.Set("X-Backup-Action", strings.Repeat("b", 64))
			}
		}
		if authenticated {
			r.AddCookie(&http.Cookie{Name: "session", Value: f.web})
		}
		if raw {
			r.Header.Set("Content-Type", "application/octet-stream")
			r.Header.Set("X-Archive-Password", `"archive-secret"`)
		} else {
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		if scenario == "guarded-initiation" && (action == "create" || action == "upload") {
			if lostInitial[f] == nil {
				lostInitial[f] = map[string]bool{}
			}
			if !lostInitial[f][action] {
				lostInitial[f][action] = true
				finished := make(chan *httptest.ResponseRecorder, 1)
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
					observed := httptest.NewRecorder()
					f.router.ServeHTTP(observed, request)
					finished <- observed
					conn, _, err := w.(http.Hijacker).Hijack()
					if err == nil {
						_ = conn.Close()
					}
				}))
				defer server.Close()
				online, err := http.NewRequest("POST", server.URL+r.URL.Path, r.Body)
				if err != nil {
					t.Fatal(err)
				}
				online.Header = r.Header.Clone()
				response, err := server.Client().Do(online)
				if err == nil {
					response.Body.Close()
					t.Fatal("initial response was not lost")
				}
				observed := <-finished
				if observed.Code != 200 {
					t.Fatalf("lost response did not follow real accepted initiation: %d %s", observed.Code, observed.Body.String())
				}
				return httptest.NewRecorder() // deliberately no response capability/body
			}
		}
		w := httptest.NewRecorder()
		f.router.ServeHTTP(w, r)
		return w
	}
	decode := func(w *httptest.ResponseRecorder) backup.Operation {
		if w.Code != 200 {
			t.Fatalf("operation: %d %s", w.Code, w.Body)
		}
		var op backup.Operation
		if err := json.Unmarshal(w.Body.Bytes(), &op); err != nil {
			t.Fatal(err)
		}
		return op
	}
	poll := func(f *fixture, op backup.Operation) backup.Operation {
		deadline := time.Now().Add(60 * time.Second)
		for op.Phase != "ready" && op.Phase != "complete" && op.Phase != "failed" {
			if time.Now().After(deadline) {
				t.Fatalf("timeout: %+v", op)
			}
			time.Sleep(20 * time.Millisecond)
			r := httptest.NewRequest("POST", "/settings/backup/status", nil)
			r.Header.Set("Sec-Fetch-Site", "same-origin")
			r.AddCookie(f.cookie)
			r.Header.Set("X-CSRF-Token", f.csrf)
			r.Header.Set("X-Backup-Operation", op.ID)
			w := httptest.NewRecorder()
			f.router.ServeHTTP(w, r)
			op = decode(w)
		}
		if op.Phase == "failed" {
			if scenario != "development-schema-mismatch" && scenario != "release-mismatch" {
				t.Fatalf("operation failed: %+v", op)
			}
		}
		return op
	}
	src, dst := instances[0], instances[1]
	// Every mutation, including raw upload, must reject absent CSRF before DB work.
	for _, action := range []string{"create", "restore", "download", "upload"} {
		r := httptest.NewRequest("POST", "/settings/backup/"+action, strings.NewReader("bad"))
		r.AddCookie(&http.Cookie{Name: "session", Value: src.web})
		w := httptest.NewRecorder()
		src.router.ServeHTTP(w, r)
		if w.Code != 400 {
			t.Fatalf("missing CSRF %s: %d", action, w.Code)
		}
	}
	queryInitiation := func(f *fixture, id string) backup.InitiationReceipt {
		r := httptest.NewRequest("POST", "/settings/backup/action-status", nil)
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		r.AddCookie(f.cookie)
		r.Header.Set("X-CSRF-Token", f.csrf)
		r.Header.Set("X-Backup-Action", id)
		w := httptest.NewRecorder()
		f.router.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("initiation query %d %s", w.Code, w.Body.String())
		}
		var receipt backup.InitiationReceipt
		if err := json.Unmarshal(w.Body.Bytes(), &receipt); err != nil {
			t.Fatal(err)
		}
		return receipt
	}
	created := request(src, "create", strings.NewReader("archive_password=archive-secret"), false, true)
	var op backup.Operation
	if scenario == "guarded-initiation" {
		// Discard the initial result entirely; the client only knows its pre-send
		// capability. Query the real manager, then use the existing status protocol.
		receipt := queryInitiation(src, strings.Repeat("a", 64))
		if !receipt.Available {
			t.Fatalf("lost create response %+v", receipt)
		}
		op = poll(src, backup.Operation{ID: receipt.OperationID, Phase: "queued"})
		if duplicate := request(src, "create", strings.NewReader("archive_password=archive-secret"), false, true); duplicate.Code != 409 {
			t.Fatalf("create duplicate %d %s", duplicate.Code, duplicate.Body.String())
		}
	} else {
		op = poll(src, decode(created))
	}
	values := url.Values{"operation": {op.ID}, "current_password": {"wrong"}}
	if w := request(src, "download", strings.NewReader(values.Encode()), false, true); w.Code != 403 {
		t.Fatalf("wrong password: %d", w.Code)
	}
	values.Set("current_password", "account-0")
	archive := request(src, "download", strings.NewReader(values.Encode()), false, true)
	if archive.Code != 200 || !strings.Contains(archive.Header().Get("Content-Disposition"), ".age") {
		t.Fatalf("download %d", archive.Code)
	}
	if scenario == "development-schema-mismatch" {
		if _, err := dst.pool.Exec(ctx, "ALTER TABLE companies ADD COLUMN development_only text"); err != nil {
			t.Fatal(err)
		}
	}
	uploaded := request(dst, "upload", strings.NewReader(archive.Body.String()), true, true)
	if scenario == "guarded-initiation" {
		receipt := queryInitiation(dst, strings.Repeat("b", 64))
		if !receipt.Available {
			t.Fatalf("lost upload response %+v", receipt)
		}
		op = poll(dst, backup.Operation{ID: receipt.OperationID, Phase: "queued"})
		if duplicate := request(dst, "upload", strings.NewReader("must not validate twice"), true, true); duplicate.Code != 409 {
			t.Fatalf("upload duplicate %d %s", duplicate.Code, duplicate.Body.String())
		}
	} else {
		op = poll(dst, decode(uploaded))
	}
	if scenario == "development-schema-mismatch" || scenario == "release-mismatch" {
		want := backup.FailureSchemaMismatch
		if scenario == "release-mismatch" {
			want = backup.FailureReleaseMismatch
		}
		if op.Phase != "failed" || op.Failure.Category != want {
			t.Fatalf("expected %s: %+v", want, op)
		}
		if scenario == "development-schema-mismatch" && op.Failure.Message != "The archive schema differs from the trusted destination schema. Verify release and migration state before retrying." {
			t.Fatalf("genuine schema mismatch message changed: %q", op.Failure.Message)
		}
		settings := dst.client.CompanySettings.Query().OnlyX(ctx)
		content, err := os.ReadFile(filepath.Join(dst.uploads, "logo.png"))
		if settings.BusinessName != "Instance 1" || err != nil || string(content) != "source-bytes-1" {
			t.Fatal("rejected archive modified destination")
		}
		if _, err := dst.sessions.Validate(ctx, dst.web); err != nil {
			t.Fatal("rejected archive invalidated session", err)
		}
		return
	}
	wantKind := backup.BuildDevelopment
	if scenario == "release-to-development" {
		wantKind = backup.BuildRelease
	}
	// Capability polling omits archive metadata. Review uses current authority.
	reviewRequest := httptest.NewRequest("POST", "/settings/backup/review", nil)
	reviewRequest.Header.Set("Sec-Fetch-Site", "same-origin")
	reviewRequest.Header.Set("X-CSRF-Token", dst.csrf)
	reviewRequest.Header.Set("X-Backup-Operation", op.ID)
	reviewRequest.AddCookie(dst.cookie)
	reviewResponse := httptest.NewRecorder()
	dst.router.ServeHTTP(reviewResponse, reviewRequest)
	if reviewResponse.Code != 401 {
		t.Fatalf("sessionless review: %d", reviewResponse.Code)
	}
	reviewRequest.AddCookie(&http.Cookie{Name: "session", Value: dst.web})
	reviewResponse = httptest.NewRecorder()
	dst.router.ServeHTTP(reviewResponse, reviewRequest)
	op = decode(reviewResponse)
	if op.SourceName != "Instance 0" || op.ArchiveDigest == "" || op.BuildKind != wantKind {
		t.Fatalf("review %+v", op)
	}
	values = url.Values{"operation": {op.ID}, "archive_digest": {op.ArchiveDigest}, "current_password": {"account-1"}, "confirmation": {"Instance 0"}}
	if w := request(dst, "restore", strings.NewReader(values.Encode()), false, true); w.Code != 400 {
		t.Fatalf("destination mismatch %d", w.Code)
	}
	values.Set("confirmation", "Instance 1")
	var sourceEpoch, destinationEpoch string
	if err := src.pool.QueryRow(ctx, `SELECT epoch::text FROM session_instance`).Scan(&sourceEpoch); err != nil {
		t.Fatal(err)
	}
	if err := dst.pool.QueryRow(ctx, `SELECT epoch::text FROM session_instance`).Scan(&destinationEpoch); err != nil {
		t.Fatal(err)
	}
	op = poll(dst, decode(request(dst, "restore", strings.NewReader(values.Encode()), false, true)))
	if op.Phase != "complete" || !dst.control.EmailDisabled() {
		t.Fatal("restore protections missing")
	}
	if err := dst.manager.RefreshConnections(); err != nil {
		t.Fatal(err)
	}
	restoredPolicy, err := emailpolicy.Read(ctx, dst.pool, false)
	if err != nil || restoredPolicy.Enabled || restoredPolicy.Epoch == sourceEpoch || restoredPolicy.Epoch == destinationEpoch {
		t.Fatalf("restored generation/policy: %+v %v", restoredPolicy, err)
	}
	t.Logf("source epoch=%s destination epoch=%s restored policy=%+v", sourceEpoch, destinationEpoch, restoredPolicy)
	for _, token := range []string{src.web, dst.web} {
		if _, err := dst.sessions.Validate(ctx, token); err == nil {
			t.Fatal("web session survived")
		}
	}
	for _, token := range []string{src.mobile, dst.mobile} {
		if _, err := dst.sessions.ValidateMobile(ctx, token); err == nil {
			t.Fatal("mobile session survived")
		}
	}
	api := apiv1.NewRouter(dst.pool, dst.client, dst.sessions)
	for i, token := range []string{src.mobile, dst.mobile} {
		r := httptest.NewRequest("GET", "/me", nil)
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("X-FreeFSM-Session-Epoch", []string{sourceEpoch, destinationEpoch}[i])
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != 401 || !strings.Contains(w.Body.String(), `"recovery_disposition":"locked_review"`) {
			t.Fatalf("restored API recovery=%d %s", w.Code, w.Body.String())
		}
	}
	settings, err := services.NewCompanySettingsService(dst.client).Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	password, err := credentials.Open(settings.SMTPPassword)
	if err != nil || password != "smtp-0" || settings.BusinessName != "Instance 0" || settings.InvoiceLogoPath != filepath.Join(dst.uploads, "logo.png") {
		t.Fatal("restored settings, credential or relocated logo did not match")
	}
	content, err := os.ReadFile(settings.InvoiceLogoPath)
	if err != nil || string(content) != "source-bytes-0" {
		t.Fatalf("file: %q %v", content, err)
	}
	// A capability still cannot mutate after the old session has gone.
	if w := request(dst, "restore", strings.NewReader(values.Encode()), false, false); w.Code != 401 {
		t.Fatalf("sessionless mutation: %d", w.Code)
	}
	// Normal login and the dedicated gate action use the restored account.
	reopened, err := instancecontrol.New(dst.control.StateDir())
	if err != nil || !reopened.EmailDisabled() {
		t.Fatalf("durable gate: %v", err)
	}
	restartConfig := dst.managerConfig
	restartConfig.Control = reopened
	restarted, err := backup.New(restartConfig)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Shutdown()
	statusRouter := NewBackupRouter(nil, restarted, reopened, nil, nil, nil, "", nil)
	queryReconstructed := func() backup.Operation {
		r := httptest.NewRequest("POST", "/settings/backup/status", nil)
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		r.Header.Set("X-CSRF-Token", dst.csrf)
		r.Header.Set("X-Backup-Operation", op.ID)
		r.AddCookie(dst.cookie)
		w := httptest.NewRecorder()
		statusRouter.ServeHTTP(w, r)
		return decode(w)
	}
	reconstructed := queryReconstructed()
	if !reconstructed.Reconstructed || reconstructed.Phase != "complete" || reconstructed.Release != "verified-open" || reconstructed.Outcome != "restore" || reconstructed.SourceName != "" || reconstructed.ArchiveDigest != "" {
		t.Fatalf("original capability after map loss: %+v", reconstructed)
	}
	recoverAdmission(t, restarted)
	bindFixtureEmailPolicy(dst.pool, reopened, restarted)
	if next := queryReconstructed(); next.Phase == "complete" || next.Release == "verified-open" {
		t.Fatalf("later startup transition acknowledged old release: %+v", next)
	}
	web := New(dst.pool, dst.client, dst.sessions, &config.Config{UploadDir: dst.uploads}, reopened)
	csrf := nosurf.New(middleware.CSRFToken(web))
	csrf.SetIsTLSFunc(func(*http.Request) bool { return false })
	web = reopened.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := restarted.RefreshConnections(); err != nil {
			t.Fatal(err)
		}
		csrf.ServeHTTP(w, r)
	}))
	for _, old := range []string{src.web, dst.web} {
		r := httptest.NewRequest("GET", "/sessions", nil)
		r.AddCookie(&http.Cookie{Name: "session", Value: old})
		w := httptest.NewRecorder()
		web.ServeHTTP(w, r)
		if w.Code != http.StatusSeeOther || !strings.HasPrefix(w.Header().Get("Location"), "/login") {
			t.Fatalf("old browser ordinary route: %d %s", w.Code, w.Header().Get("Location"))
		}
	}
	user := dst.client.User.Query().OnlyX(ctx)
	login := url.Values{"email": {user.Email}, "password": {"account-0"}}
	post := func(path string, form url.Values, session *http.Cookie, token string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		r.Header.Set("X-CSRF-Token", token)
		r.AddCookie(dst.cookie)
		if session != nil {
			r.AddCookie(session)
		}
		w := httptest.NewRecorder()
		web.ServeHTTP(w, r)
		return w
	}
	w := post("/login", login, nil, dst.csrf)
	if w.Code != 303 {
		t.Fatalf("restored login: %d %s", w.Code, w.Body)
	}
	var session *http.Cookie
	for _, cookie := range w.Result().Cookies() {
		if cookie.Name == "session" {
			session = cookie
		}
	}
	if session == nil {
		t.Fatal("restored login missing session")
	}
	// Fresh mobile credentials must come through the production pairing protocol,
	// approved by the freshly authenticated restored browser, not direct DB issuance.
	started := pairingCall(api, "/pairings", `{"device_name":"Restored phone","operation_id":"`+newOperationKey()+`"}`)
	var pairing struct {
		Data struct {
			DeviceCode string `json:"device_code"`
			UserCode   string `json:"user_code"`
		}
	}
	if started.Code != 201 || json.Unmarshal(started.Body.Bytes(), &pairing) != nil {
		t.Fatalf("fresh pairing start: %d", started.Code)
	}
	review := post("/pair/review", url.Values{"code": {pairing.Data.UserCode}}, session, dst.csrf)
	match := regexp.MustCompile(`name="review_token" value="([^"]+)"`).FindStringSubmatch(review.Body.String())
	if review.Code != 200 || len(match) != 2 {
		t.Fatalf("fresh pairing review: %d", review.Code)
	}
	if approved := post("/pair/approve", url.Values{"review_token": {html.UnescapeString(match[1])}, "device_name": {"Restored phone"}}, session, dst.csrf); approved.Code != 200 {
		t.Fatalf("fresh pairing approval: %d", approved.Code)
	}
	redeemed := pairingCall(api, "/pairings/redeem", `{"device_code":"`+pairing.Data.DeviceCode+`","operation_id":"`+newOperationKey()+`"}`)
	var credential struct {
		Data struct {
			Token string `json:"token"`
		}
	}
	if redeemed.Code != 201 || json.Unmarshal(redeemed.Body.Bytes(), &credential) != nil || credential.Data.Token == "" {
		t.Fatalf("fresh pairing redemption: %d", redeemed.Code)
	}
	probe := httptest.NewRequest("GET", "/me", nil)
	probe.Header.Set("Authorization", "Bearer "+credential.Data.Token)
	probe.Header.Set("X-FreeFSM-Session-Epoch", restoredPolicy.Epoch)
	allowed := httptest.NewRecorder()
	api.ServeHTTP(allowed, probe)
	if allowed.Code != 200 {
		t.Fatalf("fresh paired ordinary access: %d", allowed.Code)
	}
	r := httptest.NewRequest("GET", "/settings", nil)
	r.AddCookie(session)
	w = httptest.NewRecorder()
	web.ServeHTTP(w, r)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Outbound email is disabled.") {
		t.Fatalf("persistent notice: %d", w.Code)
	}
	if w := post("/settings/test-email", url.Values{"recipient": {"test@example.test"}}, session, dst.csrf); w.Code != 503 {
		t.Fatalf("disabled test-email: %d", w.Code)
	}
	if w := post("/settings/enable-email", nil, session, ""); w.Code != 400 || !reopened.EmailDisabled() {
		t.Fatal("enable lacked CSRF protection")
	}
	policy, err := emailpolicy.Read(ctx, dst.pool, false)
	if err != nil {
		t.Fatal(err)
	}
	if w := post("/settings/enable-email", url.Values{"save_action_id": {newOperationKey()}, "save_revision": {policy.Review()}}, session, dst.csrf); w.Code != 303 || reopened.EmailDisabled() {
		t.Fatalf("explicit enable: %d", w.Code)
	}
}
