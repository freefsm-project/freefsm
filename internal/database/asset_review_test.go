package database

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

type assetReviewEdit struct {
	name, from, to string
}

func TestLoadAssetIdentityReview(t *testing.T) {
	inventory := AssetIdentityReview{
		Snapshot: "identity",
		Evidence: json.RawMessage(`[{"id":9007199254740993,"association_start":null,"number":null,"ownership_class":null,"custom":{"Tag":1,"tag":2}}]`),
	}
	want := inventory
	want.Reviewer, want.Reason = "Reviewer", "Private explanation"
	want.Resolutions = []AssetIdentityResolution{{ID: 9007199254740993, Number: "PUMP", OwnershipClass: "company_owned"}}
	checkAssetReviewFile(t, "FREEFSM_ASSET_REVIEW_FILE", want, func() (any, error) {
		return loadAssetIdentityReview(inventory)
	}, "invalid Asset identity review", []assetReviewEdit{
		{"alias resolutions", `"resolutions"`, `"Resolutions"`},
		{"duplicate resolutions", `"resolutions"`, `"resolutions": [], "resolutions"`},
		{"duplicate ownership", `"ownership_class": "company_owned"`, `"ownership_class": "customer_owned", "ownership_class": "company_owned"`},
		{"alias ownership", `"ownership_class": "company_owned"`, `"Ownership_Class": "company_owned"`},
		{"alias and original", `"number": "PUMP"`, `"NUMBER": "private", "number": "PUMP"`},
		{"escaped duplicate ID", `"number": "PUMP"`, `"number": "PUMP", "\u0069d": 9007199254740993`},
		{"unknown resolution field", `"number": "PUMP"`, `"number": "PUMP", "customer_id": 42`},
		{"null number", `"number": "PUMP"`, `"number": null`},
	})
}

func TestLoadAssetAssociationReview(t *testing.T) {
	inventory := AssetAssociationReview{
		Snapshot: "observed", cutoverSnapshot: "projected",
		Evidence: json.RawMessage(`[{"asset_id":9007199254740993,"effective_date":null,"job_links":[{"effective_date":null,"custom":{"Tag":1,"tag":2}}]}]`),
	}
	want := inventory
	want.Reviewer, want.Reason = "Reviewer", "Private explanation"
	want.AdministratorReviewed, want.RetainObservedUnknownDates = true, true
	checkAssetReviewFile(t, "FREEFSM_ASSET_ASSOCIATION_REVIEW_FILE", want, func() (any, error) {
		return loadAssetAssociationReview(inventory)
	}, "invalid Asset association review", []assetReviewEdit{
		{"duplicate approval", `"administrator_reviewed"`, `"administrator_reviewed": false, "administrator_reviewed"`},
		{"alias approval", `"administrator_reviewed"`, `"Administrator_Reviewed"`},
		{"alias and original", `"retain_observed_unknown_dates"`, `"RETAIN_OBSERVED_UNKNOWN_DATES": false, "retain_observed_unknown_dates"`},
		{"escaped duplicate retention", `"retain_observed_unknown_dates"`, `"retain_observed_unknown_dates": false, "\u0072etain_observed_unknown_dates"`},
		{"private snapshot", `"snapshot"`, `"cutoverSnapshot": "private", "snapshot"`},
	})
}

func checkAssetReviewFile(t *testing.T, env string, want any, load func() (any, error), invalid string, edits []assetReviewEdit) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "private-review.json")
	t.Setenv(env, path)
	write := func(t *testing.T, data string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	export, err := json.MarshalIndent(want, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	valid := string(export) + "\n"
	write(t, valid)
	if got, err := load(); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("formatted review: got %#v, %v; want %#v", got, err, want)
	}

	edits = append(edits,
		assetReviewEdit{"unknown field", `"reason"`, `"private_key": "secret", "reason"`},
		assetReviewEdit{"alias reviewer", `"reviewer"`, `"REVIEWER"`},
		assetReviewEdit{"duplicate reason", `"reason"`, `"reason": "private", "reason"`},
		assetReviewEdit{"duplicate nested evidence", `"Tag": 1`, `"Tag": 0, "\u0054ag": 1`},
		assetReviewEdit{"invalid UTF-8", "Reviewer", "Reviewer\xff"},
		assetReviewEdit{"second document", "\n}", "\n} {}"},
	)
	for _, edit := range edits {
		t.Run(edit.name, func(t *testing.T) {
			data := strings.Replace(valid, edit.from, edit.to, 1)
			if data == valid {
				t.Fatal("fixture edit did not match")
			}
			write(t, data)
			if _, err := load(); err == nil || err.Error() != invalid {
				t.Fatalf("expected safe diagnostic %q, got %v", invalid, err)
			}
		})
	}
	for name, data := range map[string]string{
		"rounded evidence ID": strings.Replace(valid, "9007199254740993", "9007199254740992", 1),
		"invented date":       strings.Replace(valid, `: null`, `: "2020-01-01"`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			write(t, data)
			if _, err := load(); err == nil {
				t.Fatal("accepted changed evidence")
			}
		})
	}
}
