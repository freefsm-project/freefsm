package handlers

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/freefsm-project/freefsm/internal/authorization"
	"github.com/freefsm-project/freefsm/internal/ent/status"
)

func TestJobEditorsRetainHistoricalAssetSlotHTTP(t *testing.T) {
	pool, client, router, sessions, company, admin := permissionHTTPFixture(t)
	ctx := context.Background()
	cookie := sessionCookie(t, ctx, sessions, admin)
	c := client.Customer.Create().SetCompanyID(company).SetDisplayName("Owner").SaveX(ctx)
	typ := client.AssetType.Create().SetCompanyID(company).SetName("Equipment").SaveX(ctx)
	asset := client.Asset.Create().SetCompanyID(company).SetCustomerID(c.ID).SetOwnershipClass("customer_owned").SetAssetTypeID(typ.ID).SetName("Historical equipment").SaveX(ctx)
	j := client.Job.Create().SetCompanyID(company).SetCustomerID(c.ID).SetAssetID(asset.ID).SetJobType("Work").SaveX(ctx)
	path := fmt.Sprintf("/jobs/%d", j.ID)
	_, err := pool.Exec(ctx, `UPDATE job_asset_links SET operational=false,unlinked_at=clock_timestamp() WHERE job_id=$1`, j.ID)
	historyCheck(t, err)
	edit := requestBody(t, router, cookie, "GET", path+"/edit", 200)
	if !regexp.MustCompile(`<select[^>]*id="job-asset-select"[^>]*disabled[^>]*data-selected="0"`).MatchString(edit) {
		t.Fatal("historical Asset selected as current in details")
	}
	links := requestBody(t, router, cookie, "GET", path+"/links", 200)
	assertContains(t, links, `value="retain" selected`)
	masterPost(t, router, cookie, path+"/links", url.Values{"asset_id": {"retain"}}, 303)
	got := client.Job.GetX(ctx, j.ID)
	if got.AssetID == nil || *got.AssetID != asset.ID {
		t.Fatal("saving relationships erased the historical selection")
	}
	refs, err := authorization.New(pool).LinkedJobAssets(ctx, authorization.Actor{UserID: admin}, j.ID)
	historyCheck(t, err)
	if len(refs) != 1 || refs[0].Operational || !refs[0].Unlinked {
		t.Fatal("saving relationships revived a historical Asset link")
	}
}

func TestJobEditorsRespectMasterScopeHTTP(t *testing.T) {
	pool, client, router, sessions, company, admin := permissionHTTPFixture(t)
	ctx := context.Background()
	c := client.Customer.Create().SetID(831101).SetCompanyID(company).SetDisplayName("PRIVATE_OWNER").SaveX(ctx)
	l := client.Location.Create().SetID(831102).SetCompanyID(company).SetObjectType("customer").SetObjectID(c.ID).SetTitle("PRIVATE_SITE").SaveX(ctx)
	p := client.Project.Create().SetID(831103).SetCompanyID(company).SetCustomerID(c.ID).SetName("PRIVATE_PROJECT").SaveX(ctx)
	a := client.CustomerContact.Create().SetID(831104).SetCompanyID(company).SetCustomerID(c.ID).SetFirstName("PRIVATE_CONTACT").SaveX(ctx)
	typ := client.AssetType.Create().SetCompanyID(company).SetName("Equipment").SaveX(ctx)
	asset := client.Asset.Create().SetID(831105).SetCompanyID(company).SetCustomerID(c.ID).SetOwnershipClass("customer_owned").SetAssetTypeID(typ.ID).SetName("PRIVATE_ASSET").SaveX(ctx)
	j := client.Job.Create().SetCompanyID(company).SetCustomerID(c.ID).SetCustomerContactID(a.ID).SetProjectID(p.ID).SetLocationID(l.ID).SetAssetID(asset.ID).SetJobType("Work").SaveX(ctx)
	path := fmt.Sprintf("/jobs/%d", j.ID)
	auth := authorization.New(pool)
	actor := authorization.Actor{UserID: admin}
	grants := []authorization.Grant{{Permission: "job.view", Scope: authorization.All}, {Permission: "job.edit", Scope: authorization.All}, {Permission: "job.relations.edit", Scope: authorization.All}}
	role, err := auth.SaveRole(ctx, actor, 0, "Restricted planner", grants)
	historyCheck(t, err)
	u := client.User.Create().SetCompanyID(company).SetName("Planner").SetEmail("editor111@test").SetPasswordHash("hash").SetRole("tech").SaveX(ctx)
	historyCheck(t, auth.AssignUser(ctx, actor, u.ID, role))
	cookie := sessionCookie(t, ctx, sessions, u.ID)
	for _, suffix := range []string{"/links", "/contacts", "/edit"} {
		body := requestBody(t, router, cookie, "GET", path+suffix, 200)
		if regexp.MustCompile(`"83110[1-5]"`).MatchString(body) || strings.Contains(body, "PRIVATE_") {
			t.Errorf("%s disclosed a restricted master ID or label", suffix)
		}
	}
	masterPost(t, router, cookie, path, url.Values{"form_mode": {"edit"}, "job_id": {fmt.Sprint(j.ID)}, "job_type": {"Revised"}}, 303)
	got := client.Job.GetX(ctx, j.ID)
	if got.JobType != "Revised" || got.CustomerID != c.ID || got.CustomerContactID == nil || *got.CustomerContactID != a.ID || got.ProjectID == nil || *got.ProjectID != p.ID || got.LocationID == nil || *got.LocationID != l.ID || got.AssetID == nil || *got.AssetID != asset.ID {
		t.Fatal("planning changed a restricted link")
	}
	masterPost(t, router, cookie, path+"/contacts", url.Values{}, 403)
	masterPost(t, router, cookie, path+"/links", url.Values{"location_id": {"0"}, "asset_id": {"0"}, "project_id": {"0"}}, 404)
	masterPost(t, router, cookie, path, url.Values{"form_mode": {"edit"}, "job_id": {fmt.Sprint(j.ID)}, "job_type": {"Denied"}, "customer_contact_id": {"0"}}, 404)
	locationGrants := append(grants, authorization.Grant{Permission: "location.view", Scope: authorization.All})
	limited, err := auth.SaveRole(ctx, actor, 0, "Location curator", locationGrants)
	historyCheck(t, err)
	historyCheck(t, auth.AssignUser(ctx, actor, u.ID, limited))
	body := requestBody(t, router, cookie, "GET", path+"/links", 200)
	assertNotContains(t, body, `name="project_id"`)
	assertContains(t, body, l.Title)
	stale := currentJobFormValues(t, router, cookie, path+"/links", url.Values{"location_id": {fmt.Sprint(l.ID)}})
	editor, err := auth.SaveRole(ctx, actor, 0, "Location and Contact planner", append(locationGrants,
		authorization.Grant{Permission: "customer.view", Scope: authorization.All},
		authorization.Grant{Permission: "contact.view", Scope: authorization.All}))
	historyCheck(t, err)
	historyCheck(t, auth.AssignUser(ctx, actor, u.ID, editor))
	staleDetails := map[string]url.Values{}
	for field, id := range map[string]int64{"location_id": l.ID, "customer_contact_id": a.ID} {
		staleDetails[field] = currentJobFormValues(t, router, cookie, path, url.Values{
			"form_mode": {"edit"}, "job_id": {fmt.Sprint(j.ID)}, "job_type": {"Denied"},
			field: {fmt.Sprint(id)},
		})
	}
	historyCheck(t, auth.AssignUser(ctx, actor, u.ID, role))
	for field, form := range staleDetails {
		if w := jobRepairRawPost(router, cookie, path, form); w.Code != 404 {
			t.Fatalf("planning accepted unchanged %s after View loss: %d", field, w.Code)
		}
	}
	if w := jobRepairRawPost(router, cookie, path+"/links", stale); w.Code != 404 {
		t.Fatalf("lost Location View accepted a submitted ID: %d", w.Code)
	}
	historyCheck(t, auth.AssignUser(ctx, actor, u.ID, limited))
	masterPost(t, router, cookie, path+"/links", url.Values{"location_id": {"0"}}, 303)
	got = client.Job.GetX(ctx, j.ID)
	if got.JobType != "Revised" || got.LocationID != nil || got.ProjectID == nil || *got.ProjectID != p.ID || got.CustomerContactID == nil || *got.CustomerContactID != a.ID {
		t.Fatal("partial relationship edit did not preserve restricted links")
	}
	var audited bool
	historyCheck(t, pool.QueryRow(ctx, `SELECT count(*)=1 AND bool_and(detail->'links_before'->>'LocationID'='831102'
		AND detail->'links_after'->>'LocationID'='0' AND detail->'links_after'->>'ProjectID'='831103')
		FROM authorization_audit WHERE actor_id=$1 AND target_type='job' AND target_id=$2 AND action='job.relations.edit'`, u.ID, j.ID).Scan(&audited))
	if !audited {
		t.Fatal("expected precisely the authorized change in relationship history")
	}
}

func TestJobEditorArchivedRetentionHTTP(t *testing.T) { jobEditorArchivedRetention(t, false) }

func TestJobEditorArchivedRetentionBrowser(t *testing.T) {
	if os.Getenv("BROWSER_TESTS") != "1" {
		t.Skip("set BROWSER_TESTS=1")
	}
	jobEditorArchivedRetention(t, true)
}

func jobEditorArchivedRetention(t *testing.T, browser bool) {
	pool, client, router, sessions, company, admin := permissionHTTPFixture(t)
	ctx := context.Background()
	c := client.Customer.Create().SetCompanyID(company).SetDisplayName("Owner").SaveX(ctx)
	p := client.Project.Create().SetID(841101).SetCompanyID(company).SetCustomerID(c.ID).SetName("HIDDEN_PROJECT").SaveX(ctx)
	l := client.Location.Create().SetID(841102).SetCompanyID(company).SetObjectType("customer").SetObjectID(c.ID).SetTitle("HIDDEN_SITE").SaveX(ctx)
	a := client.CustomerContact.Create().SetID(841103).SetCompanyID(company).SetCustomerID(c.ID).SetFirstName("HIDDEN_CONTACT").SaveX(ctx)
	b := client.CustomerContact.Create().SetCompanyID(company).SetCustomerID(c.ID).SetFirstName("Visible Contact").SaveX(ctx)
	done := client.Status.Query().Where(status.CompanyIDEQ(company), status.CategoryKeyEQ("job:completed")).FirstX(ctx)
	j := client.Job.Create().SetCompanyID(company).SetCustomerID(c.ID).SetStatusID(done.ID).SetCustomerContactID(a.ID).SetLocationID(l.ID).SetProjectID(p.ID).SetJobType("Finished").SaveX(ctx)
	path := fmt.Sprintf("/jobs/%d", j.ID)
	adminCookie := sessionCookie(t, ctx, sessions, admin)
	masterPost(t, router, adminCookie, path+"/contacts", url.Values{"contact_ids": {fmt.Sprint(a.ID), fmt.Sprint(b.ID)}}, 303)
	client.Project.UpdateOneID(p.ID).SetDeletedAt(time.Now()).ExecX(ctx)
	masterPost(t, router, adminCookie, fmt.Sprintf("/customers/%d/locations/%d/delete", c.ID, l.ID), nil, 303)
	masterPost(t, router, adminCookie, fmt.Sprintf("/customers/%d/contacts/%d/delete", c.ID, a.ID), nil, 303)
	auth := authorization.New(pool)
	actor := authorization.Actor{UserID: admin}
	var grants []authorization.Grant
	for _, key := range []string{"job.view", "job.create", "job.edit", "job.relations.edit", "customer.view", "project.view", "location.view", "contact.view"} {
		grants = append(grants, authorization.Grant{Permission: key, Scope: authorization.All})
	}
	role, err := auth.SaveRole(ctx, actor, 0, "Active records only", grants)
	historyCheck(t, err)
	u := client.User.Create().SetCompanyID(company).SetName("Planner").SetEmail("archive111@test").SetPasswordHash("hash").SetRole("tech").SaveX(ctx)
	historyCheck(t, auth.AssignUser(ctx, actor, u.ID, role))
	cookie := sessionCookie(t, ctx, sessions, u.ID)
	if browser {
		server := newInteractionBrowserServer(t, router)
		defer server.Close()
		ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, "node", "testdata/browser/job-editor-retention.cjs", server.URL, cookie.Value, path).CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	} else {
		newForm := requestBody(t, router, cookie, "GET", fmt.Sprintf("/jobs/new?customer_id=%d", c.ID), 200)
		assertNotContains(t, newForm, l.Title)
		for _, suffix := range []string{"/links", "/contacts", "/edit"} {
			body := requestBody(t, router, cookie, "GET", path+suffix, 200)
			if regexp.MustCompile(`"84110[1-3]"`).MatchString(body) || strings.Contains(body, "HIDDEN_") {
				t.Errorf("%s exposed an archived master", suffix)
			}
		}
		for _, replacement := range []string{"0", fmt.Sprint(b.ID)} {
			masterPost(t, router, cookie, path, url.Values{
				"form_mode": {"edit"}, "job_id": {fmt.Sprint(j.ID)}, "job_type": {"Denied"},
				"customer_contact_id": {replacement},
			}, 404)
		}
		assertContains(t, requestBody(t, router, cookie, "GET", path+"/edit", 200), `value="Finished"`)
		masterPost(t, router, cookie, path+"/contacts", url.Values{}, 303)
	}
	links, err := auth.LinkedJobContacts(ctx, actor, j.ID)
	historyCheck(t, err)
	got := client.Job.GetX(ctx, j.ID)
	if len(links) != 1 || links[0].ID != a.ID || got.CustomerContactID == nil || *got.CustomerContactID != a.ID || got.LocationID == nil || *got.LocationID != l.ID || got.ProjectID == nil || *got.ProjectID != p.ID {
		t.Fatal("unchecking all visible Contacts did not preserve only archived links")
	}
	if browser {
		return
	}
	// A newly granted archived View must not widen an already-open editor's
	// replacement set. Capture the actual previous form, not a fresh revision.
	form := requestBody(t, router, cookie, "GET", path+"/contacts", 200)
	values := currentJobFormValues(t, router, cookie, path+"/contacts", url.Values{})
	match := regexp.MustCompile(`name="contact_review" value="([^"]+)"`).FindStringSubmatch(form)
	if len(match) != 2 {
		t.Fatal("Contact editor missing reviewed selection")
	}
	values.Set("contact_review", match[1])
	archiveRole, err := auth.SaveRole(ctx, actor, 0, "Contact history", append(grants, authorization.Grant{Permission: "contact.archived.view", Scope: authorization.All}))
	historyCheck(t, err)
	historyCheck(t, auth.AssignUser(ctx, actor, u.ID, archiveRole))
	if w := jobRepairRawPost(router, cookie, path+"/contacts", values); w.Code != 409 {
		t.Fatalf("permission change widened the previous selection: %d", w.Code)
	}
	form = requestBody(t, router, cookie, "GET", path+"/contacts", 200)
	assertContains(t, form, a.FirstName)
	masterPost(t, router, cookie, path+"/contacts", url.Values{}, 303)
	if client.Job.GetX(ctx, j.ID).CustomerContactID != nil {
		t.Fatal("explicit authorized removal retained the scalar")
	}
}
