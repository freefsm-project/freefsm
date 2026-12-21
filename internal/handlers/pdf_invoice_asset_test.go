package handlers

import (
	"context"
	"fmt"
	"testing"
	"time"

	apiv1 "github.com/freefsm-project/freefsm/internal/api/v1"
	"github.com/freefsm-project/freefsm/internal/ent/status"
)

func TestInvoiceAssetSourceDriftHTTP(t *testing.T) {
	for _, drift := range []string{"company", "historical", "unlinked", "archived"} {
		t.Run(drift, func(t *testing.T) { checkInvoiceAssetDrift(t, drift) })
	}
}

func checkInvoiceAssetDrift(t *testing.T, drift string) {
	pool, client, router, sessions, company, admin := permissionHTTPFixture(t)
	ctx := context.Background()
	c := client.Customer.Create().SetCompanyID(company).SetDisplayName("Invoice Customer").SaveX(ctx)
	typ := client.AssetType.Create().SetCompanyID(company).SetName("Equipment").SaveX(ctx)
	a := client.Asset.Create().SetCompanyID(company).SetCustomerID(c.ID).SetOwnershipClass("customer_owned").SetName("Linked pump").SetSerialNumber("PUMP-421").SetAssetTypeID(typ.ID).SaveX(ctx)
	completed := client.Status.Query().Where(status.CompanyIDEQ(company), status.CategoryKeyEQ("job:completed")).FirstX(ctx)
	j := client.Job.Create().SetCompanyID(company).SetCustomerID(c.ID).SetAssetID(a.ID).SetStatusID(completed.ID).SetJobType("Maintenance").SaveX(ctx)
	i := client.Invoice.Create().SetCompanyID(company).SetCustomerID(c.ID).SetJobID(j.ID).SetTitle("Service").SetInvoiceDate(time.Now()).SetDueDate(time.Now()).SaveX(ctx)
	path := fmt.Sprintf("/invoices/%d", i.ID)
	cookie := sessionCookie(t, ctx, sessions, admin)
	api := apiv1.NewRouter(pool, client, sessions)
	token, err := sessions.CreateMobile(ctx, admin, "Invoice Asset review")
	historyCheck(t, err)
	call := func(method, suffix, body string, status int) pdfHistoricalExchange {
		t.Helper()
		return pdfHistoricalCall(t, api, token, method, path+"/pdf/"+suffix, body, status)
	}
	assertContains(t, requestBody(t, router, cookie, "GET", path, 200), "Linked pump")
	source := call("GET", "source", "", 200)
	assertContains(t, source.Response, "PUMP-421")
	review := pdfHistoricalData(t, source)["source_token"].(string)
	generate := func(status int) pdfHistoricalExchange {
		return call("POST", "generate", fmt.Sprintf(`{"operation_id":%q,"job_id":%d,"source_token":%q,"depends_on":[]}`, newOperationKey(), j.ID, review), status)
	}
	version := pdfHistoricalData(t, generate(200))["version_id"]
	original := requestBody(t, router, cookie, "GET", path+"/pdf", 200)

	// Keep the compatibility ID and Customer intact in every case.
	switch drift {
	case "company":
		var other int64
		historyCheck(t, pool.QueryRow(ctx, `INSERT INTO companies(name,slug) VALUES('Other','other-pump') RETURNING id`).Scan(&other))
		_, err = pool.Exec(ctx, `UPDATE assets SET company_id=$1 WHERE id=$2`, other, a.ID)
	case "historical":
		_, err = pool.Exec(ctx, `UPDATE job_asset_links SET operational=false WHERE job_id=$1`, j.ID)
	case "unlinked":
		_, err = pool.Exec(ctx, `UPDATE job_asset_links SET unlinked_at=clock_timestamp() WHERE job_id=$1`, j.ID)
	case "archived":
		_, err = pool.Exec(ctx, `UPDATE assets SET deleted_at=clock_timestamp() WHERE id=$1`, a.ID)
	}
	historyCheck(t, err)
	generate(409)
	assertNotContains(t, call("GET", "source", "", 200).Response, "PUMP-421")
	assertNotContains(t, requestBody(t, router, cookie, "GET", path, 200), "Linked pump")
	expectStatus(t, router, cookie, "GET", path+"/pdf", 404)
	if got := call("GET", fmt.Sprintf("versions/%v?confirm_stale=1", version), "", 200); got.Response != original {
		t.Fatal("confirmed download changed retained bytes")
	}
}
