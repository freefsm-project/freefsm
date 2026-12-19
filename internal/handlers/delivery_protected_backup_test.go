package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	apiv1 "github.com/freefsm-project/freefsm/internal/api/v1"
	"github.com/freefsm-project/freefsm/internal/authorization"
	"github.com/freefsm-project/freefsm/internal/config"
	"github.com/freefsm-project/freefsm/internal/delivery"
	"github.com/jackc/pgx/v5"
)

func TestDeliveryProtectedBackupRestoreReconciliationAPI(t *testing.T) {
	dsn := os.Getenv("FREEFSM_BACKUP_TEST_ADMIN_URL")
	if dsn == "" {
		t.Skip("FREEFSM_BACKUP_TEST_ADMIN_URL disposable cluster required")
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, dsn)
	historyCheck(t, err)
	t.Cleanup(func() { historyCheck(t, admin.Close(ctx)) })
	src := newHistoryBackupInstance(t, admin, dsn, "Protected Delivery source")
	dst := newHistoryBackupInstance(t, admin, dsn, "Protected Delivery destination")
	customer := src.client.Customer.Create().SetCompanyID(src.company).SetDisplayName("Delivery customer").SaveX(ctx)
	job := src.client.Job.Create().SetCompanyID(src.company).SetCustomerID(customer.ID).SetJobType("Work").SaveX(ctx)
	doc := src.client.Estimate.Create().SetCompanyID(src.company).SetCustomerID(customer.ID).SetJobID(job.ID).SetTitle("Protected Delivery").SaveX(ctx)
	_, err = src.pool.Exec(ctx, `UPDATE company_settings SET smtp_from='sender@example.test',smtp_host='localhost' WHERE company_id=$1`, src.company)
	historyCheck(t, err)
	web := New(src.pool, src.client, src.sessions, &config.Config{UploadDir: src.uploadDir}, src.control)
	cookie := sessionCookie(t, ctx, src.sessions, src.actor)
	expectStatus(t, web, cookie, "POST", fmt.Sprintf("/estimates/%d/pdf/save", doc.ID), 303)
	var version int64
	historyCheck(t, src.pool.QueryRow(ctx, `SELECT id FROM document_pdf_versions WHERE document_type='estimate' AND document_id=$1`, doc.ID).Scan(&version))

	auth := authorization.New(src.pool)
	actor := authorization.Actor{UserID: src.actor}
	role, err := auth.SaveRole(ctx, actor, 0, "Delivery recovery", []authorization.Grant{
		{Permission: "job.view", Scope: authorization.Assigned},
		{Permission: "estimate.view", Scope: authorization.Assigned},
		{Permission: "estimate.delivery.request", Scope: authorization.Assigned},
		{Permission: "estimate.pdf.download", Scope: authorization.Assigned},
		{Permission: "estimate.pdf.generate", Scope: authorization.Assigned},
	})
	historyCheck(t, err)
	user := src.client.User.Create().SetCompanyID(src.company).SetEmail("delivery@example.test").SetName("Field").SetPasswordHash("hash").SetRole("tech").SaveX(ctx)
	historyCheck(t, auth.AssignUser(ctx, actor, user.ID, role))
	assignFieldDocumentCreator(t, src.pool, job.ID, user.ID)
	token, err := src.sessions.CreateMobile(ctx, user.ID, "Delivery before restore")
	historyCheck(t, err)

	server := func(f *historyBackupInstance) *httptest.Server {
		outbox := delivery.New(f.pool, "")
		outbox.SetInstanceControl(f.control)
		api := apiv1.NewRouterWithDelivery(f.pool, f.client, f.sessions, config.APIConfig{SyncPerClient: 100}, nil, outbox)
		s := httptest.NewServer(f.control.Middleware(api))
		t.Cleanup(s.Close)
		return s
	}
	api := server(src)
	directory, key := t.TempDir(), "delivery-restore-"+newOperationKey()
	historyCheck(t, os.Chmod(directory, 0700))
	retryDirectory := t.TempDir()
	historyCheck(t, os.Chmod(retryDirectory, 0700))
	var accepted string
	var observed json.RawMessage
	protected := func(phase string) string {
		t.Helper()
		input, err := json.Marshal(map[string]any{
			"phase": phase, "directory": directory, "key": key, "url": api.URL,
			"token": token, "version": version, "accepted": accepted, "retryDirectory": retryDirectory,
			"observed": observed,
		})
		historyCheck(t, err)
		bounded, cancel := context.WithTimeout(ctx, time.Minute)
		defer cancel()
		cmd := exec.CommandContext(bounded, "node", "../api/v1/testdata/delivery-restored-history.cjs")
		cmd.Stdin = bytes.NewReader(input)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		output, err := cmd.Output()
		if err != nil {
			t.Fatalf("protected Delivery %s: %v\n%s", phase, err, stderr.String())
		}
		return strings.TrimSpace(string(output))
	}
	t.Cleanup(func() { protected("cleanup") })
	counts := func(f *historyBackupInstance, wantDeliveries, wantOperations int) {
		t.Helper()
		var deliveries, receipts, admissions int
		historyCheck(t, f.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM document_deliveries),
			(SELECT count(*) FROM delivery_operations),
			(SELECT count(*) FROM operation_admissions WHERE operation_type='estimate.delivery.request')`).Scan(&deliveries, &receipts, &admissions))
		if deliveries != wantDeliveries || receipts != wantOperations || admissions != wantOperations {
			t.Fatalf("%s deliveries=%d receipts=%d admissions=%d; want %d deliveries and %d operations", f.name, deliveries, receipts, admissions, wantDeliveries, wantOperations)
		}
	}
	accepted = protected("snapshot")
	counts(src, 1, 1)
	tables := []string{"document_deliveries", "document_delivery_events", "document_pdf_versions", "delivery_operations"}
	before := historyDurableRows(t, src.pool, tables)
	src.roundTripTo(t, dst, func() {
		// Two commits outside the archive: one observed, one with a lost reply.
		t.Cleanup(func() { protected("cleanup-retries") })
		observed = json.RawMessage(protected("after"))
		counts(src, 3, 3)
	})
	historyCheck(t, dst.manager.RefreshConnections())
	if _, err := dst.sessions.ValidateMobile(ctx, token); err == nil {
		t.Fatal("restore retained original bearer")
	}
	api = server(dst)
	token, err = dst.sessions.CreateMobile(ctx, user.ID, "Restored Delivery")
	historyCheck(t, err)
	other, err := dst.sessions.CreateMobile(ctx, src.actor, "Different restored user")
	historyCheck(t, err)
	if w := boundedAPICall(api.Config.Handler, other, "GET", "/delivery-operations/"+accepted, ""); w.Code != 404 {
		t.Fatalf("another user could inspect restored receipt: %d", w.Code)
	}
	protected("recover")
	counts(dst, 1, 1)
	historyEqual(t, "read-only Delivery reconciliation", historyDurableRows(t, dst.pool, tables), before)

	if !dst.control.EmailDisabled() {
		t.Fatal("restore did not disable outbound mail")
	}
	web = New(dst.pool, dst.client, dst.sessions, &config.Config{UploadDir: dst.uploadDir}, dst.control)
	cookie = sessionCookie(t, ctx, dst.sessions, src.actor)
	body := requestBody(t, web, cookie, "GET", "/settings/mail", 200)
	fieldPost(t, web, cookie, "/settings/enable-email", url.Values{
		"save_action_id": {compositionInput(t, body, "save_action_id")},
		"save_revision":  {compositionInput(t, body, "save_revision")},
	}, 303)
	protected("reviewed")
	counts(dst, 2, 2)
	_, err = dst.pool.Exec(ctx, `DELETE FROM authorization_grants WHERE role_id=$1 AND permission='estimate.delivery.request'`, role)
	historyCheck(t, err)
	protected("denied")
	counts(dst, 2, 3)
}
