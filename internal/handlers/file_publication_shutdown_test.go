package handlers

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/freefsm-project/freefsm/internal/authorization"
)

func TestFilePublicationShutdownCommitBoundaryHTTP(t *testing.T) {
	pool, client, router, sessions, company, admin := permissionHTTPFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	customer := client.Customer.Create().SetCompanyID(company).SetDisplayName("Publication boundary").SaveX(ctx)
	actor := authorization.Actor{UserID: admin}
	authority := authorization.New(pool)
	role, err := authority.SaveRole(ctx, actor, 0, "File publisher", []authorization.Grant{
		{Permission: "customer.view", Scope: authorization.All}, {Permission: "file.upload", Scope: authorization.All},
	})
	if err != nil {
		t.Fatal(err)
	}
	user := client.User.Create().SetCompanyID(company).SetName("Publisher").SetEmail("publisher@test").SetRole("tech").SetPasswordHash("unused").SaveX(ctx)
	if err := authority.AssignUser(ctx, actor, user.ID, role); err != nil {
		t.Fatal(err)
	}
	cookie := sessionCookie(t, ctx, sessions, user.ID)
	operation := newOperationKey()
	const contents = "recorded attachment"
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	if err := form.WriteField("publication_id", operation); err != nil {
		t.Fatal(err)
	}
	file, err := form.CreateFormFile("file", "boundary.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(file, contents); err != nil {
		t.Fatal(err)
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	post := func(server *httptest.Server) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, "POST", fmt.Sprintf("%s/files?object_type=customer&object_id=%d", server.URL, customer.ID), bytes.NewReader(body.Bytes()))
		if err != nil {
			return nil, err
		}
		req.AddCookie(cookie)
		req.Header.Set("Content-Type", form.FormDataContentType())
		req.Header.Set("HX-Request", "true")
		return server.Client().Do(req)
	}

	// Hold this fixture's audit table. FileAction has already inserted the File
	// and its publication receipt in the same transaction when its audit waits.
	lifetime, stop := context.WithCancel(ctx)
	server := httptest.NewUnstartedServer(router)
	server.Config.BaseContext = func(net.Listener) context.Context { return lifetime }
	server.Start()
	defer server.Close()
	defer stop()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(context.Background())
	if _, err := tx.Exec(ctx, `LOCK TABLE authorization_audit IN SHARE MODE`); err != nil {
		t.Fatal(err)
	}
	var blocker int
	if err := tx.QueryRow(ctx, `SELECT pg_backend_pid()`).Scan(&blocker); err != nil {
		t.Fatal(err)
	}
	type exchange struct {
		response *http.Response
		err      error
	}
	done := make(chan exchange, 1)
	go func() {
		res, err := post(server)
		done <- exchange{res, err}
	}()
	waitExportBlocker(t, ctx, pool, blocker)
	stop()
	before := <-done
	if before.err != nil {
		t.Fatalf("expected a wire response to the canceled publication: %v", before.err)
	}
	before.response.Body.Close()
	if before.response.StatusCode != http.StatusInternalServerError || before.response.Header.Get("File-ID") != "" {
		t.Fatalf("uncommitted publication: status=%d file=%q", before.response.StatusCode, before.response.Header.Get("File-ID"))
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	server.Close()

	checkCounts := func(want int) {
		t.Helper()
		var files, admissions, receipts, audits int
		if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM files),
			(SELECT count(*) FROM operation_admissions WHERE operation_id=$1),
			(SELECT count(*) FROM file_publications WHERE operation_id=$1),
			(SELECT count(*) FROM authorization_audit WHERE action='file.upload' AND outcome='success')`, operation).
			Scan(&files, &admissions, &receipts, &audits); err != nil {
			t.Fatal(err)
		}
		if files != want || admissions != want || receipts != want || audits != want {
			t.Fatalf("want %d each: files=%d admissions=%d receipts=%d audits=%d", want, files, admissions, receipts, audits)
		}
	}
	checkCounts(0)

	// net/http buffers the small publication response. Abort the TCP exchange
	// after the real handler returns but before those headers reach the client.
	lost := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		router.ServeHTTP(w, r)
		panic(http.ErrAbortHandler)
	}))
	defer lost.Close()
	res, err := post(lost)
	if res != nil {
		res.Body.Close()
		t.Fatalf("lost acknowledgment reached the client: %d", res.StatusCode)
	}
	if !errors.Is(err, io.EOF) {
		t.Fatalf("expected connection closed without a response: %v", err)
	}
	checkCounts(1)
	const evidence = `SELECT f.id, f.file_path, to_jsonb(a)::text FROM file_publications p
		JOIN files f ON f.id=p.file_id
		JOIN authorization_audit a ON a.target_type='file' AND a.target_id=f.id
		WHERE p.operation_id=$1 AND p.user_id=$2 AND p.client_key='web'
		AND f.uploaded_by=$2 AND f.object_type='customer' AND f.object_id=$3
		AND a.actor_id=$2 AND a.action='file.upload' AND a.outcome='success'
		AND a.detail->>'publication_id'=p.operation_id::text`
	readEvidence := func() (int64, string) {
		t.Helper()
		var id int64
		var path, audit string
		if err := pool.QueryRow(ctx, evidence, operation, user.ID, customer.ID).Scan(&id, &path, &audit); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(path)
		if err != nil || string(data) != contents {
			t.Fatalf("committed file bytes differ: %v", err)
		}
		return id, audit
	}
	id, audit := readEvidence()
	restarted := httptest.NewServer(router)
	defer restarted.Close()
	replay, err := post(restarted)
	if err != nil {
		t.Fatal(err)
	}
	replay.Body.Close()
	if replay.StatusCode != http.StatusOK || replay.Header.Get("File-ID") != strconv.FormatInt(id, 10) {
		t.Fatalf("same operation replay: status=%d file=%q, want %d", replay.StatusCode, replay.Header.Get("File-ID"), id)
	}
	checkCounts(1)
	if replayID, replayAudit := readEvidence(); replayID != id || replayAudit != audit {
		t.Fatal("replay rewrote the original File identity or audit")
	}
}
