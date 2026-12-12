package handlers

import (
	"context"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/freefsm-project/freefsm/internal/credentials"
	"github.com/freefsm-project/freefsm/internal/delivery"
	"github.com/freefsm-project/freefsm/internal/services"
	"github.com/google/uuid"
)

func TestQueuedSMTPUsesCurrentTransportAndFrozenSender(t *testing.T) {
	pool, client, _, _, company, admin := permissionHTTPFixture(t)
	ctx := context.Background()
	_, err := pool.Exec(ctx, `UPDATE company_settings SET smtp_host='old.invalid',smtp_from='original@example.com'`)
	if err != nil {
		t.Fatal(err)
	}
	c := client.Customer.Create().SetCompanyID(company).SetDisplayName("Transport customer").SaveX(ctx)
	doc := client.Estimate.Create().SetCompanyID(company).SetCustomerID(c.ID).SetTitle("Frozen estimate").SaveX(ctx)
	svc := delivery.New(pool, "")
	d, err := svc.Queue(ctx, delivery.Actor{ID: admin, CompanyID: company, Role: "admin"}, delivery.QueueRequest{Key: uuid.New(), Document: delivery.DocumentRef{Type: "estimate", ID: doc.ID}, Snapshot: delivery.Snapshot{To: []string{"original-recipient@example.com"}, Subject: "Original subject", TextBody: "Original text", HTMLBody: "<p>Original HTML</p>", PDF: []byte("frozen attachment"), PDFFilename: "original.pdf"}})
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	message := make(chan string, 1)
	go func() {
		conn, e := listener.Accept()
		if e != nil {
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
		p := textproto.NewConn(conn)
		_ = p.PrintfLine("220 test smtp")
		var envelope string
		for {
			line, e := p.ReadLine()
			if e != nil {
				return
			}
			if strings.HasPrefix(line, "MAIL FROM:") || strings.HasPrefix(line, "RCPT TO:") {
				envelope += line + "\n"
			}
			if line == "DATA" {
				_ = p.PrintfLine("354 send")
				data, _ := io.ReadAll(p.DotReader())
				message <- envelope + string(data)
				_ = p.PrintfLine("250 accepted")
			} else {
				_ = p.PrintfLine("250 ok")
			}
		}
	}()
	if _, err := pool.Exec(ctx, `UPDATE company_settings SET smtp_host='127.0.0.1',smtp_port=$1,smtp_from='replacement@example.com',estimate_email_body='Replacement body',estimate_email_html='<p>Replacement HTML</p>'`, listener.Addr().(*net.TCPAddr).Port); err != nil {
		t.Fatal(err)
	}
	processed, err := svc.ProcessOne(ctx, delivery.NewSMTPSender(services.NewEmailService(services.NewCompanySettingsService(client))), delivery.NopAcceptanceHook{})
	if err != nil || !processed {
		t.Fatalf("worker: %v %v", processed, err)
	}
	select {
	case msg := <-message:
		for _, want := range []string{"MAIL FROM:<original@example.com>", "RCPT TO:<original-recipient@example.com>", "From: original@example.com", "Message-ID: " + d.MessageID, "Original text", "Original HTML", "original.pdf", "ZnJvemVuIGF0dGFjaG1lbnQ="} {
			if !strings.Contains(msg, want) {
				t.Fatalf("frozen MIME missing %q: %s", want, msg)
			}
		}
		if strings.Contains(msg, "replacement") {
			t.Fatal("transport settings rewrote content")
		}
	case <-time.After(time.Second):
		t.Fatal("new transport not used")
	}
	history, err := svc.History(ctx, company, delivery.DocumentRef{Type: "estimate", ID: doc.ID})
	if err != nil || len(history) != 1 || history[0].State != "accepted" || history[0].DeliveredAt != nil {
		t.Fatalf("SMTP fabricated delivery evidence: %+v %v", history, err)
	}
}

func TestProviderFailureCannotDiscloseStoredCredentialHTTP(t *testing.T) {
	pool, _, router, sessions, _, admin := permissionHTTPFixture(t)
	ctx := context.Background()
	t.Setenv("FREEFSM_CREDENTIAL_KEYS", "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=")
	encrypted, err := credentials.Seal("smtp-provider-secret-canary")
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	rejected := make(chan bool, 1)
	go func() {
		ok := false
		defer func() { rejected <- ok }()
		conn, e := listener.Accept()
		if e != nil {
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
		p := textproto.NewConn(conn)
		if p.PrintfLine("220 test smtp") != nil {
			return
		}
		hello, e := p.ReadLine()
		if e != nil || !strings.HasPrefix(hello, "EHLO ") || p.PrintfLine("250 test smtp") != nil {
			return
		}
		from, e := p.ReadLine()
		if e != nil || from != "MAIL FROM:<sender@example.com>" {
			return
		}
		ok = p.PrintfLine("550 smtp-provider-secret-canary %s provider diagnostic", encrypted) == nil
	}()
	if _, err := pool.Exec(ctx, `UPDATE company_settings SET smtp_host='127.0.0.1',smtp_port=$1,smtp_from='sender@example.com',smtp_password=$2`, listener.Addr().(*net.TCPAddr).Port, encrypted); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, "/settings/test-email", strings.NewReader(url.Values{"recipient": {"recipient@example.com"}}.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.AddCookie(sessionCookie(t, ctx, sessions, admin))
	w := httptest.NewRecorder()
	logs := captureMailTestLogs(t)
	router.ServeHTTP(w, r)
	select {
	case ok := <-rejected:
		if !ok {
			t.Fatal("SMTP provider did not reject the expected envelope sender")
		}
	case <-time.After(time.Second):
		t.Fatal("test-email request did not reach SMTP provider")
	}
	if w.Code != 503 || !strings.Contains(w.Body.String(), "Transport submission was not confirmed") {
		t.Fatalf("unexpected provider failure response: %d", w.Code)
	}
	output := fmt.Sprint(w.Header(), w.Body.String(), logs())
	for _, secret := range []string{"smtp-provider-secret-canary", encrypted} {
		if strings.Contains(output, secret) {
			t.Fatal("provider diagnostic leaked into response or logs")
		}
	}
	var leaked bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM authorization_audit a WHERE to_jsonb(a)::text LIKE '%smtp-provider-secret-canary%' OR strpos(to_jsonb(a)::text, $1) > 0)`, encrypted).Scan(&leaked); err != nil || leaked {
		t.Fatalf("provider diagnostic leaked into audit: %v", err)
	}
	var failed int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM authorization_audit WHERE action='configuration.mail.test' AND detail->>'phase'='not_confirmed'`).Scan(&failed); err != nil || failed != 1 {
		t.Fatalf("expected one unconfirmed submission audit record: %v", err)
	}
}

// These tests already require process-exclusive environment changes (t.Setenv).
// Restore both logging APIs because slog.SetDefault also changes the log bridge.
func captureMailTestLogs(t *testing.T) func() string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "application.log")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	logger, writer, flags := slog.Default(), log.Writer(), log.Flags()
	slog.SetDefault(slog.New(slog.NewTextHandler(file, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() {
		slog.SetDefault(logger)
		log.SetOutput(writer)
		log.SetFlags(flags)
		file.Close()
	})
	return func() string {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
}
