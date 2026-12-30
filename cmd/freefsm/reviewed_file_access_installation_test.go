package main

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"
	"golang.org/x/net/html"
)

const (
	reviewPassword = "Synthetic-Review-111!"
	reviewFileBody = "Synthetic inherited Invoice attachment\n"
	reviewFileURL  = "/files/11103?download=1"
	reviewPage     = "/settings/authorization"
)

func seedReviewedAccounts(t *testing.T, db *pgx.Conn) {
	t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte(reviewPassword), bcrypt.DefaultCost)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(context.Background(), `INSERT INTO users(id,company_id,name,email,password_hash,role)
		SELECT u.id,c.id,u.name,u.email,$1,u.role FROM companies c CROSS JOIN (VALUES
			(10901,'Legacy administrator','review@example.test','admin'),
			(11101,'Original uploader','uploader@example.test','tech'),
			(11102,'Other reader','reader@example.test','tech')
		) u(id,name,email,role)`, string(hash)); err != nil {
		t.Fatal("could not seed synthetic review accounts")
	}
}

func writeReviewedFile(t *testing.T, env []string, data []byte) string {
	t.Helper()
	return writeInstallationFile(t, env, "inherited.txt", data)
}

func writeInstallationFile(t *testing.T, env []string, name string, data []byte) string {
	t.Helper()
	for _, entry := range env {
		if dir, ok := strings.CutPrefix(entry, "FREEFSM_UPLOAD_DIR="); ok && dir != "" {
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, name)
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			return path
		}
	}
	t.Fatal("missing installation upload directory")
	return ""
}

func seedReviewedFile(t *testing.T, db *pgx.Conn, env []string) string {
	t.Helper()
	path := writeReviewedFile(t, env, []byte(reviewFileBody))
	if _, err := db.Exec(context.Background(), `INSERT INTO files(id,company_id,object_type,object_id,
		original_name,stored_name,mime_type,file_size,file_path,uploaded_by)
		SELECT 11103,company_id,'invoice',id,'attached.txt','inherited.txt','text/plain',$1,$2,11101
		FROM invoices WHERE id=10904`, len(reviewFileBody), path); err != nil {
		t.Fatal(err)
	}
	return path
}

func cloneReviewedFile(t *testing.T, db *pgx.Conn, env []string, source string) {
	t.Helper()
	data, err := os.ReadFile(source)
	if err != nil || string(data) != reviewFileBody {
		t.Fatal("original attachment changed or unavailable")
	}
	// Only the absolute storage root changes when restoring the stopped copy.
	path := writeReviewedFile(t, env, data)
	tag, err := db.Exec(context.Background(), `UPDATE files SET file_path=$1 WHERE id=11103 AND file_path=$2`, path, source)
	if err != nil || tag.RowsAffected() != 1 || path == source {
		t.Fatal("expected one independent copy of the inherited attachment")
	}
}

func reviewGET(t *testing.T, client *http.Client, base, path string, want int) []byte {
	t.Helper()
	res, err := client.Get(base + path)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil || res.StatusCode != want {
		t.Fatalf("GET %s: status %d, want %d; read error: %v", path, res.StatusCode, want, err)
	}
	return body
}

// Read only the chosen form on a fresh page. The Role editor and every account
// have separate forms with overlapping names; each approval changes the snapshot.
func postReviewForm(t *testing.T, admin *http.Client, base, action, user, role string, values url.Values) {
	t.Helper()
	doc, err := html.Parse(bytes.NewReader(reviewGET(t, admin, base, reviewPage, 200)))
	if err != nil {
		t.Fatal(err)
	}
	attr := func(n *html.Node, key string) string {
		for _, a := range n.Attr {
			if a.Key == key {
				return a.Val
			}
		}
		return ""
	}
	for form := range doc.Descendants() {
		if form.Data != "form" || attr(form, "action") != reviewPage+action {
			continue
		}
		fields := url.Values{}
		for n := range form.Descendants() {
			if n.Data == "input" && attr(n, "type") == "hidden" {
				fields.Set(attr(n, "name"), attr(n, "value"))
			}
			if n.Data == "option" && role != "" && n.FirstChild != nil && n.FirstChild.Data == role {
				fields.Set("role_id", attr(n, "value"))
			}
		}
		if fields.Get("user_id") != user || (action == "/roles" && fields.Has("role_id")) {
			continue
		}
		if fields.Get("csrf_token") == "" || (action != "/roles" && fields.Get("snapshot") == "") ||
			(user != "" && (fields.Get("review") != "true" || fields.Get("role_id") == "")) {
			t.Fatalf("incomplete %s form for account %s", action, user)
		}
		for key, v := range values {
			fields[key] = v
		}
		res := submitInstallationForm(t, admin, base, reviewPage+action, fields)
		res.Body.Close()
		if res.StatusCode != 303 || res.Header.Get("Location") != reviewPage {
			t.Fatalf("review %s for account %s: unexpected response (status %d)", action, user, res.StatusCode)
		}
		return
	}
	t.Fatalf("missing %s form for account %s", action, user)
}

func checkReviewedFileAccess(t *testing.T, binary string, env []string, db *pgx.Conn) {
	t.Helper()
	for _, phase := range []string{"cutover", "restart"} {
		if !t.Run(phase, func(t *testing.T) {
			base, client := startInstallationHTTP(t, binary, env)
			login := func(email string) *http.Client {
				t.Helper()
				c := *client
				jar, err := cookiejar.New(nil)
				if err != nil {
					t.Fatal(err)
				}
				c.Jar = jar
				res := postInstallationForm(t, &c, base, "/login", url.Values{"email": {email}, "password": {reviewPassword}})
				res.Body.Close()
				if res.StatusCode != 303 || res.Header.Get("Location") != "/" {
					t.Fatalf("fixture login failed (status %d)", res.StatusCode)
				}
				return &c
			}
			admin := login("review@example.test")
			uploader := login("uploader@example.test")
			reader := login("reader@example.test")
			if phase == "cutover" {
				reviewGET(t, admin, base, "/customers", 503)
				reviewGET(t, uploader, base, reviewPage, 403)
				// Pending users cannot see the parent, so File metadata is hidden.
				reviewGET(t, reader, base, reviewFileURL, 404)

				// Fixture-only decisions. The uploader and reader share a legacy
				// label and Invoice View; only the reader receives File Download.
				postReviewForm(t, admin, base, "/roles", "", "", url.Values{"name": {"Invoice viewer"}, "grant": {"invoice.view:A"}})
				postReviewForm(t, admin, base, "/roles", "", "", url.Values{"name": {"Attachment reader"}, "grant": {"invoice.view:A", "file.download:A"}})
				postReviewForm(t, admin, base, "/assign", "10901", "Administrator", nil)
				postReviewForm(t, admin, base, "/assign", "11101", "Invoice viewer", nil)
				postReviewForm(t, admin, base, "/assign", "11102", "Attachment reader", nil)
				if migrationSnapshot(t, db, `SELECT (NOT ready AND (SELECT count(*) FROM authorization_reviews)=3
					AND NOT EXISTS (SELECT FROM users WHERE authorization_role_id IS NOT NULL))::text FROM authorization_state`) != "true" {
					t.Fatal("expected three pending approvals without active memberships")
				}
				reviewGET(t, reader, base, reviewFileURL, 404)
				postReviewForm(t, admin, base, "/cutover", "", "", url.Values{"confirmation": {"APPROVE CUTOVER"}})
			}
			reviewGET(t, admin, base, reviewPage, 200)
			reviewGET(t, reader, base, "/invoices/10904", 200)
			reviewGET(t, uploader, base, "/invoices/10904", 200)
			if string(reviewGET(t, reader, base, reviewFileURL, 200)) != reviewFileBody {
				t.Fatal("download differs from the inherited attachment")
			}
			if bytes.Contains(reviewGET(t, uploader, base, reviewFileURL, 403), []byte(reviewFileBody)) {
				t.Fatal("denial disclosed inherited attachment bytes")
			}
			assertReviewedFileDecisions(t, db)
		}) {
			return
		}
	}
}

func assertReviewedFileDecisions(t *testing.T, db *pgx.Conn) {
	t.Helper()
	const decisions = `SELECT (ready AND bootstrapped
		AND (SELECT count(*)=3 FROM users u JOIN authorization_roles r ON r.id=u.authorization_role_id
			JOIN authorization_reviews v ON v.user_id=u.id AND v.role_id=r.id AND v.approved_by=10901
			WHERE (u.id,u.role,r.name) IN ((10901,'admin','Administrator'),(11101,'tech','Invoice viewer'),(11102,'tech','Attachment reader')))
		AND (SELECT array_agg(r.name||':'||g.permission||':'||g.scope ORDER BY r.name,g.permission)
			FROM authorization_grants g JOIN authorization_roles r ON r.id=g.role_id WHERE NOT r.protected)
			= ARRAY['Attachment reader:file.download:A','Attachment reader:invoice.view:A','Invoice viewer:invoice.view:A']
		AND (SELECT count(*)=4 AND bool_and(actor_id IS NOT DISTINCT FROM 10901 AND channel='web')
			AND count(*) FILTER (WHERE action='cutover.commit')=1
			AND count(DISTINCT target_id) FILTER (WHERE action='cutover.user.approve' AND target_id IN (10901,11101,11102))=3
			FROM authorization_audit WHERE action LIKE 'cutover.%')
		AND EXISTS (SELECT FROM files WHERE id=11103 AND uploaded_by=11101 AND object_type='invoice' AND object_id=10904)
		AND NOT EXISTS (SELECT FROM file_publications))::text FROM authorization_state`
	if migrationSnapshot(t, db, decisions) != "true" {
		t.Fatal("reviewed memberships, grants, audit or inherited File attribution differ from fixture decisions")
	}
}
