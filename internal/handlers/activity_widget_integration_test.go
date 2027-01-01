package handlers

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"testing"

	"github.com/freefsm-project/freefsm/internal/authorization"
)

func TestActivityWidgetAuthorityHTTP(t *testing.T) {
	pool, client, web, sessions, company, admin := permissionHTTPFixture(t)
	ctx := context.Background()
	svc := authorization.New(pool)
	actor := authorization.Actor{UserID: admin}
	cookie := sessionCookie(t, ctx, sessions, admin)
	itemPost(t, web, cookie, "/items", url.Values{"name": {"Widget item"}, "type": {"service"}, "unit_price": {"50"}, "unit_cost": {"9876.54"}}, 303)
	var item, otherCompany int64
	historyCheck(t, pool.QueryRow(ctx, `SELECT id FROM items WHERE name='Widget item'`).Scan(&item))
	historyCheck(t, pool.QueryRow(ctx, `INSERT INTO companies(name,slug) VALUES('Other','other') RETURNING id`).Scan(&otherCompany))
	foreign := client.User.Create().SetCompanyID(otherCompany).SetName("Outside").SetEmail("outside@widget.test").SetRole("tech").SetPasswordHash("hash").SaveX(ctx)
	_, err := pool.Exec(ctx, `INSERT INTO activity_logs(company_id,actor_id,object_type,object_id,action,metadata)
		SELECT $1,$2,'user',$2,'user_updated','{"entity_name":"Widget account"}' FROM generate_series(1,26)`, company, admin)
	historyCheck(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO activity_logs(company_id,actor_id,object_type,object_id,action,metadata)
		SELECT $1,$2,kind,1,'updated','{"entity_name":"Recorded configuration"}'
		FROM generate_series(1,11) CROSS JOIN (VALUES ('tag'),('asset_type')) AS targets(kind)`, company, admin)
	historyCheck(t, err)
	itemPath := fmt.Sprintf("/items/%d/activity", item)
	userPath := fmt.Sprintf("/users/%d/activity", admin)
	history := fmt.Sprintf("/settings/activity/history?object_id=%d&object_type=user", admin)
	config, err := svc.SaveRole(ctx, actor, 0, "Configuration viewer", []authorization.Grant{
		{Permission: "configuration.tags.view", Scope: authorization.Configuration},
		{Permission: "configuration.assets.view", Scope: authorization.Configuration},
	})
	historyCheck(t, err)
	reader, err := svc.SaveRole(ctx, actor, 0, "Widget viewer", []authorization.Grant{{Permission: "item.view", Scope: authorization.All}})
	historyCheck(t, err)
	itemPost(t, web, cookie, "/items", url.Values{"name": {"Archived widget item"}, "type": {"service"}}, 303)
	var archived int64
	historyCheck(t, pool.QueryRow(ctx, `SELECT id FROM items WHERE name='Archived widget item'`).Scan(&archived))
	itemPost(t, web, cookie, fmt.Sprintf("/items/%d/delete", archived), url.Values{}, 303)
	archivedPath := fmt.Sprintf("/items/%d/activity", archived)
	expectStatus(t, web, cookie, "GET", archivedPath, 200)
	for _, label := range []string{"tech", "dispatcher", "admin"} {
		t.Run(label, func(t *testing.T) {
			user := client.User.Create().SetCompanyID(company).SetName("Reviewer").SetEmail(label + "@widget.test").SetPasswordHash("hash").SetRole(label).SaveX(ctx)
			historyCheck(t, svc.AssignUser(ctx, actor, user.ID, 1))
			viewer := sessionCookie(t, ctx, sessions, user.ID)
			body := requestBody(t, web, viewer, "GET", userPath, 200)
			assertContains(t, body, "Widget account")
			if strings.Count(body, `href="`+strings.ReplaceAll(history, "&", "&amp;")+`"`) != 2 {
				t.Fatal("Refresh and View All must both keep the exact sealed User filter")
			}
			assertContains(t, requestBody(t, web, viewer, "GET", history, 200), "Widget account")
			expectStatus(t, web, viewer, "GET", fmt.Sprintf("/users/%d/activity", foreign.ID), 404)
			expectStatus(t, web, viewer, "GET", fmt.Sprintf("/settings/activity/history?object_type=user&object_id=%d", foreign.ID), 404)
			historyCheck(t, svc.AssignUser(ctx, actor, user.ID, reader))
			expectStatus(t, web, viewer, "GET", userPath, 403)
			expectStatus(t, web, viewer, "GET", history, 403)
			expectStatus(t, web, viewer, "GET", archivedPath, 404)
			body = requestBody(t, web, viewer, "GET", itemPath, 200)
			assertContains(t, body, "Widget item")
			assertContains(t, body, fmt.Sprintf("/activity?object_id=%d&amp;object_type=item", item))
			assertNotContains(t, body, "9876.54")
			historyCheck(t, svc.AssignUser(ctx, actor, user.ID, config))
			expectStatus(t, web, viewer, "GET", itemPath, 404)
			for _, path := range []string{"/tags/activity", "/settings/assets/activity"} {
				body := requestBody(t, web, viewer, "GET", path, 200)
				assertContains(t, body, "Recorded configuration")
				assertNotContains(t, body, "View all activity")
				assertNotContains(t, body, "/settings/activity/history")
				assertContains(t, requestBody(t, web, cookie, "GET", path, 200), "View all activity")
			}
		})
	}
	_, err = pool.Exec(ctx, `UPDATE items SET company_id=$1 WHERE id=$2`, otherCompany, item)
	historyCheck(t, err)
	expectStatus(t, web, cookie, "GET", itemPath, 404)
}
