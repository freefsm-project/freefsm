package handlers

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"testing"

	"github.com/freefsm-project/freefsm/internal/exports"
	"golang.org/x/net/html"
)

// Follow rendered links and submit the rendered review form, rather than
// synthesizing export options independently of the installed collection.
func TestChildExportSelectedAndRestoredSortHTTP(t *testing.T) {
	pool, client, router, sessions, company, admin := permissionHTTPFixture(t)
	ctx := context.Background()
	cookie := sessionCookie(t, ctx, sessions, admin)
	customer := client.Customer.Create().SetCompanyID(company).SetDisplayName("Composition owner").SaveX(ctx)
	for _, kind := range []string{"contacts", "locations"} {
		t.Run(kind, func(t *testing.T) {
			var ids []int64
			for i, name := range []string{"Seam A", "Seam Z", "Seam Z", "Excluded"} {
				var id int64
				if kind == "contacts" {
					builder := client.CustomerContact.Create().SetCompanyID(company).SetCustomerID(customer.ID).SetFirstName(name)
					id = builder.SaveX(ctx).ID
				} else {
					builder := client.Location.Create().SetCompanyID(company).SetObjectType("customer").SetObjectID(customer.ID).SetTitle(name)
					id = builder.SaveX(ctx).ID
				}
				if i == 2 {
					table := "locations"
					if kind == "contacts" {
						table = "customer_contacts"
					}
					_, err := pool.Exec(ctx, "UPDATE "+table+" SET deleted_at=now() WHERE id=$1", id)
					historyCheck(t, err)
				}
				if i < 3 {
					ids = append(ids, id)
				}
			}
			for revision, sort := range []string{"name", "name_desc"} {
				query := url.Values{"search": {"Seam"}, "sort": {sort}, "archived": {"1"}, "per_page": {"25"}}
				selected := discoveryCall(router, cookie, "GET", "/"+kind+"?"+query.Encode())
				if selected.Code != 200 {
					t.Fatalf("collection: %d %s", selected.Code, selected.Body.String())
				}
				canonical, err := url.Parse(selected.Header().Get("Content-Location"))
				historyCheck(t, err)
				save := collectionStatePOST(router, cookie, "/"+kind+"/state", url.Values{"query": {canonical.RawQuery}, "revision": {fmt.Sprint(revision)}})
				if save.Code != 204 {
					t.Fatalf("save: %d %s", save.Code, save.Body.String())
				}
				restored := requestBody(t, router, cookie, "GET", "/"+kind, 200)
				for mode, page := range map[string]string{"selected": selected.Body.String(), "restored": restored} {
					t.Run(sort+"/"+mode, func(t *testing.T) {
						path := "/" + kind + "/export"
						link, _ := compositionExportHTML(t, page, path)
						if link == "" {
							t.Fatal("missing rendered export link")
						}
						u, err := url.Parse(link)
						historyCheck(t, err)
						if u.Query().Get("sort") != sort {
							t.Fatalf("lost selected sort: %s", link)
						}
						review := requestBody(t, router, cookie, "GET", link, 200)
						_, form := compositionExportHTML(t, review, path)
						for key, want := range map[string]string{"sort": sort, "search": "Seam", "archived": "1"} {
							if form.Get(key) != want {
								t.Fatalf("review lost %s: %v", key, form)
							}
						}
						if form.Get("operation_id") == "" {
							t.Fatal("missing review operation")
						}
						result := masterPost(t, router, cookie, path, form, 303)
						var raw []byte
						historyCheck(t, pool.QueryRow(ctx, `SELECT options FROM export_jobs WHERE requester_id=$1 AND operation_id=$2`, admin, form.Get("operation_id")).Scan(&raw))
						var accepted exports.MasterRecordOptions
						historyCheck(t, json.Unmarshal(raw, &accepted))
						if accepted.Sort != sort || accepted.Search != "Seam" || !accepted.Archived {
							t.Fatalf("accepted selection changed: %s", raw)
						}
						_, err = exports.Product(pool).ProcessOne(ctx)
						historyCheck(t, err)
						body := requestBody(t, router, cookie, "GET", result+"/download", 200)
						rows, err := csv.NewReader(strings.NewReader(body)).ReadAll()
						historyCheck(t, err)
						if len(rows) != 4 {
							t.Fatalf("filter/archive selection: %v", rows)
						}
						for i := range ids {
							want := ids[i]
							if sort == "name_desc" {
								want = ids[len(ids)-1-i]
							}
							if rows[i+1][0] != fmt.Sprint(want) {
								t.Fatalf("CSV order/tiebreaker: %v", rows)
							}
						}
					})
				}
			}
		})
	}
}

func compositionExportHTML(t *testing.T, body, path string) (string, url.Values) {
	t.Helper()
	doc, err := html.Parse(strings.NewReader(body))
	historyCheck(t, err)
	var link string
	fields := url.Values{}
	var walk func(*html.Node, bool)
	walk = func(n *html.Node, inForm bool) {
		attrs := map[string]string{}
		for _, attr := range n.Attr {
			attrs[attr.Key] = attr.Val
		}
		if n.Data == "a" && strings.HasPrefix(attrs["href"], path+"?") {
			link = attrs["href"]
		}
		if n.Data == "form" {
			inForm = attrs["action"] == path && attrs["method"] == "post"
		}
		if inForm && n.Data == "input" && attrs["name"] != "" {
			fields.Add(attrs["name"], attrs["value"])
		}
		for child := n.FirstChild; child != nil; child = child.NextSibling {
			walk(child, inForm)
		}
	}
	walk(doc, false)
	return link, fields
}
