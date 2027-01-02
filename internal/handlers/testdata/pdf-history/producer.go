package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	apiv1 "github.com/freefsm-project/freefsm/internal/api/v1"
	"github.com/freefsm-project/freefsm/internal/settlement"
)

// Compiled only in the pinned PDF producer archive, using its original
// settlement service and actor shape to capture pre-upgrade facts.
func init() {
	pdfHistoricalProduce = pdfProduceHistorical
}

func pdfProduceHistorical(t *testing.T, out string) {
	pool, client, web, sessions, company, admin := permissionHTTPFixture(t)
	ctx := context.Background()
	var identityMigration int
	historyCheck(t, pool.QueryRow(ctx, `SELECT count(*) FROM schema_migrations WHERE name='096_pdf_source_identity'`).Scan(&identityMigration))
	if identityMigration != 0 {
		t.Fatal("historical producer unexpectedly has source identity migration")
	}
	c := client.Customer.Create().SetCompanyID(company).SetDisplayName("Historical settlement customer").SaveX(ctx)
	j := client.Job.Create().SetCompanyID(company).SetCustomerID(c.ID).SetJobType("Historical Job").SaveX(ctx)
	cookie := sessionCookie(t, ctx, sessions, admin)
	createInvoice := func(title string) int64 {
		fieldPost(t, web, cookie, "/invoices", url.Values{"customer_id": {fmt.Sprint(c.ID)}, "job_id": {fmt.Sprint(j.ID)}, "title": {title}, "line_items": {`[{"title":"Recorded work","quantity":1,"unit_price":100}]`}}, 303)
		var id int64
		historyCheck(t, pool.QueryRow(ctx, `SELECT id FROM invoices WHERE title=$1`, title).Scan(&id))
		path := fmt.Sprintf("/invoices/%d", id)
		fieldPost(t, web, cookie, path+"/finalize", commercialReviewedValues(t, web, cookie, path, url.Values{}), 303)
		return id
	}
	paid, invoice := createInvoice("Credit provenance"), createInvoice("Populated historical Invoice")
	financial := settlement.New(pool)
	actor := settlement.Actor{ID: admin, CompanyID: company, Role: "admin"}
	today := settlement.Date(time.Now().UTC().Format("2006-01-02"))
	_, err := financial.RecordPayment(ctx, actor, settlement.RecordPaymentRequest{Operation: settlement.Operation{Key: newOperationKey()}, InvoiceID: paid, AmountCents: 15000, Method: settlement.Transfer, ReceivedDate: today, Reference: "historical-bank-reference"})
	historyCheck(t, err)
	credit, err := financial.CustomerSettlement(ctx, actor, c.ID)
	historyCheck(t, err)
	if len(credit.Sources) != 1 {
		t.Fatal("expected historical overpayment credit")
	}
	_, err = financial.ApplyCredit(ctx, actor, settlement.ApplyCreditRequest{Operation: settlement.Operation{Key: newOperationKey()}, InvoiceID: invoice, CreditID: credit.Sources[0].ID, RequestedCents: 1500, EffectiveDate: today})
	historyCheck(t, err)
	payment, err := financial.RecordPayment(ctx, actor, settlement.RecordPaymentRequest{Operation: settlement.Operation{Key: newOperationKey()}, InvoiceID: invoice, AmountCents: 2500, Method: settlement.Cash, ReceivedDate: today, Reference: "historical-cash-original"})
	historyCheck(t, err)
	_, err = financial.ReversePayment(ctx, actor, settlement.ReverseRequest{Operation: settlement.Operation{Key: newOperationKey()}, InvoiceID: invoice, ID: payment.ID, EffectiveDate: today, Reason: "Correct cash reference", Reference: "historical-cash-correction"})
	historyCheck(t, err)
	_, err = financial.RecordPayment(ctx, actor, settlement.RecordPaymentRequest{Operation: settlement.Operation{Key: newOperationKey()}, InvoiceID: invoice, AmountCents: 2500, Method: settlement.Cash, ReceivedDate: today, Reference: "historical-cash-replacement"})
	historyCheck(t, err)
	e := client.Estimate.Create().SetCompanyID(company).SetCustomerID(c.ID).SetJobID(j.ID).SetTitle("Populated historical Estimate").SetLineItems(`[{"title":"Proposed work","quantity":2,"unit_price":42}]`).SaveX(ctx)
	_, err = pool.Exec(ctx, `UPDATE company_settings SET smtp_from='sender@example.test',smtp_host='localhost' WHERE company_id=$1`, company)
	historyCheck(t, err)
	token, err := sessions.CreateMobile(ctx, admin, "Historical producer")
	historyCheck(t, err)
	api := apiv1.NewRouter(pool, client, sessions)
	capture := pdfHistoricalCapture{Token: token, Job: j.ID, Documents: []string{fmt.Sprintf("/invoices/%d", invoice), fmt.Sprintf("/estimates/%d", e.ID)}}
	historyCheck(t, pool.QueryRow(ctx, "SELECT current_schema()").Scan(&capture.Schema))
	checkpoint := func() {
		raw, err := json.MarshalIndent(capture, "", "  ")
		historyCheck(t, err)
		historyCheck(t, os.WriteFile(filepath.Join(out, "capture.json"), raw, 0600))
	}
	checkpoint()
	// Registered after the fixture: export partial history even on a later
	// assertion failure, before the fixture's schema cleanup executes.
	t.Cleanup(func() {
		pdfHistoricalCommand(t, out, nil, "pg_dump", os.Getenv("FREEFSM_TEST_DATABASE_URL"), "--no-owner", "--no-privileges", "--schema="+capture.Schema, "--file="+filepath.Join(out, "history.sql"))
	})
	for _, path := range capture.Documents {
		review := pdfHistoricalData(t, pdfHistoricalCall(t, api, token, "GET", path+"/pdf/source", "", 200))["source_token"].(string)
		capture.Reviews = append(capture.Reviews, review)
		pdfID := newOperationKey()
		intent := fmt.Sprintf(`{"operation_id":%q,"job_id":%d,"source_token":%q,"depends_on":[]}`, pdfID, j.ID, review)
		accepted := pdfHistoricalCall(t, api, token, "POST", path+"/pdf/generate", intent, 200)
		historyEqual(t, "historical PDF accepted", pdfHistoricalData(t, accepted)["outcome"], "accepted")
		capture.Terminal = append(capture.Terminal, accepted)
		failedID := newOperationKey()
		rejected := pdfHistoricalCall(t, api, token, "POST", path+"/pdf/generate", fmt.Sprintf(`{"operation_id":%q,"job_id":%d,"source_token":"unreviewed","depends_on":[]}`, failedID, j.ID), 409)
		assertContains(t, rejected.Response, "source_drift")
		capture.Terminal = append(capture.Terminal, rejected)
		version := pdfHistoricalData(t, accepted)["version_id"]
		draft := map[string]any{"pdf_version_id": version, "confirm_stale_pdf": false, "to": []string{"recipient@example.test"}, "cc": []string{}, "bcc": []string{}, "subject": "Historical message", "text_body": "Original text", "html_body": "", "extra_file_ids": []int64{}}
		raw, err := json.Marshal(draft)
		historyCheck(t, err)
		deliveryReview := pdfHistoricalData(t, pdfHistoricalCall(t, api, token, "POST", path+"/deliveries/review", string(raw), 200))["review_token"]
		draft["job_id"], draft["review_token"] = j.ID, deliveryReview
		for _, status := range []int{200, 409} {
			draft["operation_id"] = newOperationKey()
			if status == 409 {
				draft["review_token"] = "unreviewed"
			}
			raw, err := json.Marshal(draft)
			historyCheck(t, err)
			capture.Terminal = append(capture.Terminal, pdfHistoricalCall(t, api, token, "POST", path+"/deliveries", string(raw), status))
			capture.Terminal = append(capture.Terminal, pdfHistoricalCall(t, api, token, "GET", "/delivery-operations/"+draft["operation_id"].(string), "", 200))
			outcome := "accepted"
			if status == 409 {
				outcome = "source_drift"
			}
			historyEqual(t, "historical Delivery receipt", pdfHistoricalData(t, capture.Terminal[len(capture.Terminal)-1])["outcome"], outcome)
		}
		for _, id := range []string{pdfID, failedID} {
			capture.Terminal = append(capture.Terminal, pdfHistoricalCall(t, api, token, "GET", "/pdf-operations/"+id, "", 200))
		}
		checkpoint()
	}
	capture.Rows = make(map[string]string)
	for _, table := range pdfHistoricalTables {
		capture.Rows[table] = historyDurableRows(t, pool, []string{table})[table]
		checkpoint()
	}
	var allocated, applied, reversed int64
	historyCheck(t, pool.QueryRow(ctx, `SELECT
 (SELECT sum((a->>'amount_cents')::bigint) FROM jsonb_array_elements(source_snapshot->'allocations') a WHERE NOT (a->>'reversed')::boolean),
 (SELECT sum((a->>'amount_cents')::bigint) FROM jsonb_array_elements(source_snapshot->'credit_applications') a WHERE NOT (a->>'reversed')::boolean),
 (SELECT sum((a->>'amount_cents')::bigint) FROM jsonb_array_elements(source_snapshot->'allocations') a WHERE (a->>'reversed')::boolean)
 FROM document_pdf_versions WHERE document_type='invoice' AND document_id=$1`, invoice).Scan(&allocated, &applied, &reversed))
	historyEqual(t, "known active allocation", allocated, int64(2500))
	historyEqual(t, "known active application", applied, int64(1500))
	historyEqual(t, "known reversed allocation", reversed, int64(2500))
	var provenance bool
	historyCheck(t, pool.QueryRow(ctx, `SELECT
 EXISTS(SELECT 1 FROM document_pdf_versions v, jsonb_array_elements(v.source_snapshot->'allocations') a
 JOIN invoice_payments p ON p.id=(a->>'payment_id')::uuid
 JOIN settlement_reversals r ON r.operation_type='payment' AND r.operation_id=p.id
 WHERE v.document_type='invoice' AND v.document_id=$1 AND p.reference='historical-cash-original' AND (a->>'reversed')::boolean AND r.reference='historical-cash-correction')
 AND EXISTS(SELECT 1 FROM document_pdf_versions v, jsonb_array_elements(v.source_snapshot->'allocations') a
 JOIN invoice_payments p ON p.id=(a->>'payment_id')::uuid
 WHERE v.document_type='invoice' AND v.document_id=$1 AND p.reference='historical-cash-replacement' AND NOT (a->>'reversed')::boolean)
 AND EXISTS(SELECT 1 FROM document_pdf_versions v, jsonb_array_elements(v.source_snapshot->'credit_applications') a
 JOIN customer_credits c ON c.id=(a->>'credit_id')::uuid JOIN invoice_payments p ON p.id=c.source_payment_id
 WHERE v.document_type='invoice' AND v.document_id=$1 AND p.reference='historical-bank-reference' AND NOT (a->>'reversed')::boolean)
 AND EXISTS(SELECT 1 FROM document_pdf_versions WHERE document_type='estimate' AND document_id=$2 AND source_snapshot->'document'->>'title'='Populated historical Estimate')`, invoice, e.ID).Scan(&provenance))
	if !provenance {
		t.Fatal("historical source lost known document or settlement provenance")
	}
	var knownDocuments int
	historyCheck(t, pool.QueryRow(ctx, `SELECT count(*) FROM document_pdf_versions WHERE
 (document_type='invoice' AND document_id=$1 AND source_snapshot->'document'->>'title'='Populated historical Invoice' AND source_snapshot->'document'->'line_items' @> '[{"title":"Recorded work","quantity":1,"unit_price":100}]'::jsonb)
 OR (document_type='estimate' AND document_id=$2 AND source_snapshot->'document'->'line_items' @> '[{"title":"Proposed work","quantity":2,"unit_price":42}]'::jsonb)`, invoice, e.ID).Scan(&knownDocuments))
	historyEqual(t, "known document source snapshots", knownDocuments, 2)
	t.Logf("captured %d production terminal requests and responses, schema=%s", len(capture.Terminal), capture.Schema)
}
