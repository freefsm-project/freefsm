package handlers

import (
	"context"
	"fmt"
	"net/url"
	"testing"

	"github.com/freefsm-project/freefsm/internal/authorization"
)

func TestJobPlanningPreservesScalarOnlyContactHTTP(t *testing.T) {
	pool, client, router, sessions, company, admin := permissionHTTPFixture(t)
	ctx := context.Background()
	auth := authorization.New(pool)
	actor := authorization.Actor{UserID: admin}
	role, err := auth.SaveRole(ctx, actor, 0, "Planning without links", []authorization.Grant{
		{Permission: "job.view", Scope: authorization.All},
		{Permission: "job.edit", Scope: authorization.All},
		{Permission: "customer.view", Scope: authorization.All},
	})
	historyCheck(t, err)
	u := client.User.Create().SetCompanyID(company).SetName("Planner").SetEmail("planner111@test").SetPasswordHash("hash").SetRole("tech").SaveX(ctx)
	historyCheck(t, auth.AssignUser(ctx, actor, u.ID, role))
	cookie := sessionCookie(t, ctx, sessions, u.ID)
	c := client.Customer.Create().SetCompanyID(company).SetDisplayName("Owner").SaveX(ctx)
	contact := client.CustomerContact.Create().SetCompanyID(company).SetCustomerID(c.ID).SetFirstName("Historical").SaveX(ctx)
	for _, mode := range []string{"omitted", "unchanged"} {
		t.Run(mode, func(t *testing.T) {
			j := client.Job.Create().SetCompanyID(company).SetCustomerID(c.ID).SetCustomerContactID(contact.ID).SetJobType("Original").SaveX(ctx)
			// Supported legacy state: the scalar survived removal of membership.
			_, err := pool.Exec(ctx, `DELETE FROM job_contacts WHERE job_id=$1`, j.ID)
			historyCheck(t, err)
			path := fmt.Sprintf("/jobs/%d", j.ID)
			input := url.Values{"form_mode": {"edit"}, "job_id": {fmt.Sprint(j.ID)}, "customer_id": {fmt.Sprint(c.ID)}, "job_type": {"Revised"}}
			if mode == "unchanged" {
				input.Set("customer_contact_id", fmt.Sprint(contact.ID))
			}
			masterPost(t, router, cookie, path, input, 303)
			got := client.Job.GetX(ctx, j.ID)
			if got.JobType != "Revised" || got.CustomerContactID == nil || *got.CustomerContactID != contact.ID {
				t.Fatal("planning edit failed or lost retained Contact evidence")
			}
			var linked bool
			historyCheck(t, pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM job_contacts WHERE job_id=$1)`, j.ID).Scan(&linked))
			if linked {
				t.Fatal("planning edit created Contact membership without Link authority")
			}

			// Only an explicit, authorized selection should restore membership.
			adminCookie := sessionCookie(t, ctx, sessions, admin)
			masterPost(t, router, adminCookie, path+"/contacts", url.Values{}, 303)
			got = client.Job.GetX(ctx, j.ID)
			if got.CustomerContactID == nil || *got.CustomerContactID != contact.ID {
				t.Fatal("saving the empty membership set lost historical evidence")
			}
			masterPost(t, router, adminCookie, path+"/contacts", url.Values{"contact_ids": {fmt.Sprint(contact.ID)}}, 303)
			links, err := auth.LinkedJobContacts(ctx, actor, j.ID)
			historyCheck(t, err)
			if len(links) != 1 || links[0].ID != contact.ID {
				t.Fatal("explicit Contact selection did not restore membership")
			}
		})
	}
}
