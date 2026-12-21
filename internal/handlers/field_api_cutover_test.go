package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	apiv1 "github.com/freefsm-project/freefsm/internal/api/v1"
	"github.com/freefsm-project/freefsm/internal/authorization"
	"github.com/freefsm-project/freefsm/internal/ent/status"
	"github.com/freefsm-project/freefsm/internal/services"
)

func TestFieldAPISelectedLinksRequireCurrentMembershipHTTP(t *testing.T) {
	f := associationRepair(t)
	ctx := context.Background()
	c := f.client.Customer.Create().SetCompanyID(f.company).SetDisplayName("Owner").SaveX(ctx)
	next := f.client.Customer.Create().SetCompanyID(f.company).SetDisplayName("New owner").SaveX(ctx)
	other := f.asset(t, c.ID, "FIELD-OTHER")
	asset := f.asset(t, c.ID, "FIELD-SELECTED")
	sibling := f.client.CustomerContact.Create().SetCompanyID(f.company).SetCustomerID(c.ID).SetFirstName("Sibling").SaveX(ctx)
	contact := f.client.CustomerContact.Create().SetCompanyID(f.company).SetCustomerID(c.ID).SetFirstName("Selected").SaveX(ctx)
	st := f.client.Status.Query().Where(status.CompanyIDEQ(f.company), status.CategoryKeyEQ("job:completed")).FirstX(ctx)
	job := f.client.Job.Create().SetCompanyID(f.company).SetCustomerID(c.ID).SetJobType("Finished").SetStatusID(st.ID).SetAssetID(asset.ID).SetCustomerContactID(contact.ID).SaveX(ctx)
	path := fmt.Sprintf("/jobs/%d", job.ID)
	f.post(t, f.cookie, path+"/assets", url.Values{"action": {"link"}, "asset_id": {fmt.Sprint(other.ID)}}, 303)
	if _, err := f.pool.Exec(ctx, `INSERT INTO job_contacts VALUES($1,$2)`, job.ID, sibling.ID); err != nil {
		t.Fatal(err)
	}
	uid, _, _ := f.reader(t, []authorization.Grant{{Permission: "job.view", Scope: authorization.Assigned}, {Permission: "asset.view", Scope: authorization.Context}, {Permission: "contact.view", Scope: authorization.Context}})
	f.client.JobAssignment.Create().SetJobID(job.ID).SetUserID(uid).SaveX(ctx)
	api := apiv1.NewRouter(f.pool, f.client, f.sessions)
	tokens := map[string]string{}
	for name, id := range map[string]int64{"assigned": uid, "broad": f.admin} {
		token, err := f.sessions.CreateMobile(ctx, id, name)
		if err != nil {
			t.Fatal(err)
		}
		tokens[name] = token
	}
	check := func(stage string, assetID, contactID int64) {
		t.Helper()
		for scope, token := range tokens {
			for _, route := range []string{"/jobs", path} {
				body := executionAPI(t, api, token, "GET", route, nil, 200)
				var response struct{ Data json.RawMessage }
				if err := json.Unmarshal([]byte(body), &response); err != nil {
					t.Fatal(err)
				}
				raw := response.Data
				if route == path {
					raw = []byte("[" + string(raw) + "]")
				}
				var rows []map[string]json.RawMessage
				if err := json.Unmarshal(raw, &rows); err != nil || len(rows) != 1 {
					t.Fatalf("expected one Job: %s", body)
				}
				for key, want := range map[string]int64{"asset_id": assetID, "customer_contact_id": contactID} {
					got, present := rows[0][key]
					if present != (want != 0) || present && string(got) != fmt.Sprint(want) {
						t.Errorf("%s %s %s: %s=%s, want %d (0 means omitted)", stage, scope, route, key, got, want)
					}
				}
			}
		}
	}
	check("selected", asset.ID, contact.ID)
	if _, err := f.pool.Exec(ctx, `DELETE FROM job_contacts WHERE job_id=$1 AND contact_id=$2`, job.ID, contact.ID); err != nil {
		t.Fatal(err)
	}
	check("missing membership", asset.ID, 0)
	if _, err := f.pool.Exec(ctx, `UPDATE job_asset_links SET operational=false WHERE job_id=$1 AND asset_id=$2`, job.ID, asset.ID); err != nil {
		t.Fatal(err)
	}
	check("historical same-Customer link", 0, 0)
	f.post(t, f.cookie, fmt.Sprintf("/assets/%d/associations/transfer", asset.ID), url.Values{"customer_id": {fmt.Sprint(next.ID)}, "effective_date": {f.today}, "reason": {"Sale"}, "revision": {"0"}}, 303)
	check("transferred", 0, 0)
	f.client.Job.UpdateOneID(job.ID).SetAssetID(other.ID).SetCustomerContactID(sibling.ID).SaveX(ctx)
	f.client.Asset.UpdateOneID(other.ID).SetDeletedAt(time.Now()).SaveX(ctx)
	if _, err := f.pool.Exec(ctx, `UPDATE customer_contacts SET deleted_at=now() WHERE id=$1`, sibling.ID); err != nil {
		t.Fatal(err)
	}
	check("archived", 0, 0)
}

func TestFieldAPIPasswordCannotIssueMobileSession(t *testing.T) {
	_, _, _, sessions, _, admin := permissionHTTPFixture(t)
	ctx := context.Background()
	const password = "PermissionFixture1!"
	if _, err := sessions.CreateAuthenticated(ctx, admin, password, "web", ""); err != nil {
		t.Fatalf("hosted login: %v", err)
	}
	if token, err := sessions.CreateAuthenticated(ctx, admin, password, "mobile", "Legacy device"); token != "" || !errors.Is(err, services.ErrInvalidCredentials) {
		t.Fatalf("password-based mobile login: issued=%t err=%v", token != "", err)
	}
}

func TestFieldAPIFinishedJobsStayActionableUntilArchiveHTTP(t *testing.T) {
	pool, client, _, sessions, company, admin := permissionHTTPFixture(t)
	ctx := context.Background()
	customer := client.Customer.Create().SetCompanyID(company).SetDisplayName("Customer").SaveX(ctx)
	job := client.Job.Create().SetCompanyID(company).SetCustomerID(customer.ID).SetJobType("Repair").SaveX(ctx)
	api := apiv1.NewRouter(pool, client, sessions)
	token, err := sessions.CreateMobile(ctx, admin, "Field")
	if err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/jobs/%d", job.ID)
	for _, category := range []string{"job:completed", "job:canceled"} {
		intent := executionIntent(t, api, token, path, category)
		executionAPI(t, api, token, "POST", path+"/status", intent, 200)
		notes := executionNotes(t, api, token, path, "Recorded after "+category)
		executionAPI(t, api, token, "POST", path+"/field-notes", notes, 200)
		body := executionAPI(t, api, token, "GET", path, nil, 200)
		assertContains(t, body, `"category":"`+category+`"`)
		assertContains(t, body, "Recorded after "+category)
	}
	blocked := executionNotes(t, api, token, path, "Too late")
	client.Job.UpdateOneID(job.ID).SetDeletedAt(time.Now()).SaveX(ctx)
	executionAPI(t, api, token, "POST", path+"/field-notes", blocked, 403)
}

func TestFieldAPIUnreviewedChecklistIsNotAnExecutableTargetHTTP(t *testing.T) {
	f, api, token, _, _, ids := syncFixture(t, 1)
	// An imported array can look like a projection without having a reviewed
	// mapping or any corresponding canonical Subtask.
	const imported = `[{"title":"Unreviewed","id":"88544f79-8cf3-4db7-83c1-04a59b214a94","completion_revision":"64eca76c-b594-48e1-b549-37ca31962af3","completed":true,"sort_order":1}]`
	f.client.Job.UpdateOneID(ids[0]).SetSubtasks(imported).SaveX(context.Background())
	row := syncGet(t, api, token, "", 200).Records[0]
	if row["subtask_review_required"] != true || len(row["subtasks"].([]any)) != 0 {
		t.Errorf("sync missed unresolved mapping: %v", row)
	}
	for _, path := range []string{"/jobs", fmt.Sprintf("/jobs/%d", ids[0])} {
		body := executionAPI(t, api, token, "GET", path, nil, 200)
		if !strings.Contains(body, `"subtasks_review_required":true`) || !strings.Contains(body, `"subtasks":[]`) || strings.Contains(body, "Unreviewed") {
			t.Errorf("%s published an unreviewed checklist: %s", path, body)
		}
	}
}

func TestFieldAPIJobLinksFollowGrantsAcrossLegacyLabelsHTTP(t *testing.T) {
	pool, client, _, sessions, company, admin := permissionHTTPFixture(t)
	ctx := context.Background()
	svc := authorization.New(pool)
	actor := authorization.Actor{UserID: admin}
	customer := client.Customer.Create().SetCompanyID(company).SetDisplayName("Customer").SaveX(ctx)
	project := client.Project.Create().SetCompanyID(company).SetCustomerID(customer.ID).SetName("Project").SaveX(ctx)
	job := client.Job.Create().SetCompanyID(company).SetCustomerID(customer.ID).SetProjectID(project.ID).SetJobType("Repair").SaveX(ctx)
	api := apiv1.NewRouter(pool, client, sessions)
	grants := []authorization.Grant{{Permission: "job.view", Scope: authorization.All}}
	for _, links := range []bool{false, true} {
		if links {
			grants = append(grants, authorization.Grant{Permission: "project.view", Scope: authorization.All}, authorization.Grant{Permission: "customer.view", Scope: authorization.All})
		}
		role, err := svc.SaveRole(ctx, actor, 0, fmt.Sprintf("Links %t", links), grants)
		if err != nil {
			t.Fatal(err)
		}
		for _, label := range []string{"dispatcher", "tech"} {
			user := client.User.Create().SetCompanyID(company).SetEmail(fmt.Sprintf("%s-%t@test", label, links)).SetName(label).SetRole(label).SetPasswordHash("hash").SaveX(ctx)
			if err := svc.AssignUser(ctx, actor, user.ID, role); err != nil {
				t.Fatal(err)
			}
			token, err := sessions.CreateMobile(ctx, user.ID, "Field")
			if err != nil {
				t.Fatal(err)
			}
			for _, path := range []string{"/jobs", fmt.Sprintf("/jobs/%d", job.ID)} {
				body := executionAPI(t, api, token, "GET", path, nil, 200)
				if !strings.Contains(body, "Repair") || strings.Contains(body, `"project_id"`) != links || strings.Contains(body, `"customer_id"`) != links || strings.Contains(body, `"line_items"`) {
					t.Errorf("%s %s links=%t: %s", label, path, links, body)
				}
			}
		}
	}
}
