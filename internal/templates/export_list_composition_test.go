package templates

import (
	"context"
	"html"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/a-h/templ"
	"github.com/freefsm-project/freefsm/internal/middleware"
)

func TestMasterExportLinksPreserveResolvedListSort(t *testing.T) {
	grants := map[string]bool{}
	for _, resource := range []string{"contact", "location", "asset", "project", "item", "pricebook", "cost"} {
		grants[resource+".view/A"] = true
		grants[resource+".export/A"] = true
	}
	base := context.WithValue(context.Background(), middleware.UserKey, &middleware.UserInfo{
		NavigationGrants: grants,
		ItemPermissions:  map[string]bool{"pricebook.view": true},
	})
	for _, tc := range []struct {
		name      string
		component templ.Component
		paths     []string
		filters   url.Values
	}{
		{"assets", AssetListContent(AssetListPageData{Search: "pump", CustomerID: 42, AssetTypeID: 3, Archived: true}), []string{"/assets/export"}, url.Values{"customer_id": {"42"}, "asset_type_id": {"3"}, "archived_only": {"1"}}},
		{"projects", ProjectListContent(ProjectListPageData{Search: "pump", StatusID: 7}), []string{"/projects/export"}, url.Values{"status_id": {"7"}}},
		{"items", ItemsListContent(ItemListPageData{Search: "pump", Archived: true}), []string{"/items/export", "/pricebook/export", "/items/cost/export"}, url.Values{"archived_only": {"1"}, "search_sku": {"1"}}},
		{"contacts", CustomerChildrenPage(CustomerChildrenData{Kind: "contact", Search: "pump", CustomerID: 42, PerPage: 25}), []string{"/contacts/export"}, url.Values{"customer_id": {"42"}}},
		{"locations", CustomerChildrenPage(CustomerChildrenData{Kind: "location", Search: "pump", CustomerID: 42, PerPage: 25}), []string{"/locations/export"}, url.Values{"customer_id": {"42"}}},
	} {
		sorts := []string{"name", "name_desc"}
		if tc.name == "assets" || tc.name == "projects" {
			sorts = []string{"updated"}
		} else if tc.name == "items" {
			sorts = []string{"name"}
		}
		for _, sort := range sorts {
			t.Run(tc.name+"/"+sort, func(t *testing.T) {
				ctx := WithListPresentation(base, ListPresentation{Key: tc.name, Values: url.Values{"sort": {sort}, "page": {"3"}, "per_page": {"25"}}, Revision: 9})
				var out strings.Builder
				if err := tc.component.Render(ctx, &out); err != nil {
					t.Fatal(err)
				}
				found := map[string]bool{}
				for _, match := range regexp.MustCompile(`href="([^"]+)"`).FindAllStringSubmatch(out.String(), -1) {
					link, err := url.Parse(html.UnescapeString(match[1]))
					if err != nil {
						t.Fatal(err)
					}
					for _, path := range tc.paths {
						if link.Path != path {
							continue
						}
						found[path] = true
						query := link.Query()
						if query.Get("sort") != sort || query.Get("search") != "pump" {
							t.Errorf("%s lost resolved selection: %v", path, query)
						}
						for key, values := range tc.filters {
							if query.Get(key) != values[0] {
								t.Errorf("%s lost %s: %v", path, key, query)
							}
						}
						for _, key := range []string{"page", "per_page", "revision"} {
							if query.Has(key) {
								t.Errorf("%s leaked %s", path, key)
							}
						}
					}
				}
				for _, path := range tc.paths {
					if !found[path] {
						t.Errorf("missing export link %s", path)
					}
				}
			})
		}
	}
}
