package database

import (
	"strings"
	"testing"
	"time"
)

func TestDecodeLegacyPaymentsPreservesEvidence(t *testing.T) {
	const original = `{"id":"paper-17", "amount":90071992547409.93,"method":"check","date":"2020-01-02","reference":" 001 ","notes":"Original recorded note","actor_id":9007199254740993,"created_at":"2020-01-03T07:00:00-05:00"}`
	const missing = `{"amount":1,"method":"cash","date":"2020-01-02"}`
	const unknown = `{"id":"","amount":0.01,"method":"cash","date":"2020-01-02","actor_id":null,"created_at":null}`
	got, err := decodeLegacyPayments("[" + original + "," + missing + "," + unknown + "]")
	if err != nil || len(got) != 3 {
		t.Fatalf("decoded %d payments: %v", len(got), err)
	}
	for i, source := range []string{original, missing, unknown} {
		if string(got[i].source) != source {
			t.Errorf("source %d changed: %s", i, got[i].source)
		}
	}
	p := got[0]
	if p.id != "paper-17" || p.amountCents != 9007199254740993 || p.method != "check" ||
		p.date.Format(time.DateOnly) != "2020-01-02" || p.reference != " 001 " || p.notes != "Original recorded note" ||
		p.actorID == nil || *p.actorID != 9007199254740993 ||
		p.createdAt == nil || !p.createdAt.Equal(time.Date(2020, 1, 3, 12, 0, 0, 0, time.UTC)) {
		t.Fatalf("recorded payment changed: %+v", p)
	}
	for _, p := range got[1:] {
		if p.actorID != nil || p.createdAt != nil || p.id != "" {
			t.Errorf("invented attribution: %+v", p)
		}
	}
	for _, stamp := range []string{
		"2020-02-29T12:00:00.123456Z",
		"2020-03-01T03:59:00.1234560000+15:59",
		"2020-02-28T20:01:00.1234560-15:59",
	} {
		entry := `{"amount":1,"method":"cash","date":"2020-02-29","created_at":"` + stamp + `"}`
		got, err := decodeLegacyPayments("[" + entry + "]")
		want := time.Date(2020, 2, 29, 12, 0, 0, 123456000, time.UTC)
		if err != nil || len(got) != 1 || got[0].createdAt == nil || !got[0].createdAt.Equal(want) || string(got[0].source) != entry {
			t.Errorf("failed to preserve %s: %+v, %v", stamp, got, err)
		}
	}
}

func TestDecodeLegacyPaymentsRejectsAmbiguousFieldsAndTypes(t *testing.T) {
	const required = `"amount":1,"method":"cash","date":"2020-01-02"`
	for _, fields := range []string{
		`"ACTOR_ID":1`, `"Created_At":"2020-01-03T12:00:00Z"`,
		`"actor_id":1,"Actor_ID":2`, `"actor_id":null,"actor\u005fid":1`,
		`"created_at":null,"created_at":"2020-01-03T12:00:00Z"`,
		`"Amount":2`, `"amount":1`, `"METHOD":"check"`, `"Date":"2020-01-03"`,
		`"ID":"p1"`, `"Reference":"r"`, `"noteſ":"n"`, `"extra":null`,
		`"actor_id":"1"`, `"actor_id":1.5`, `"created_at":123`, `"created_at":"2020-01-02"`,
		`"id":null`, `"reference":false`, `"notes":[]`,
	} {
		if _, err := decodeLegacyPayments("[{" + required + "," + fields + "}]"); err == nil {
			t.Errorf("accepted %s", fields)
		}
	}
	for _, amount := range []string{`"1.00"`, `null`, `true`, `{}`, `0.001`, `92233720368547758.08`} {
		if _, err := decodeLegacyPayments(`[{"amount":` + amount + `,"method":"cash","date":"2020-01-02"}]`); err == nil {
			t.Errorf("accepted amount %s", amount)
		}
	}
	for _, stamp := range []string{
		"0000-01-01T12:00:00Z", "2020-02-30T12:00:00Z", "2020-01-03T1:00:00Z",
		"2020-01-03T12:00:00,1Z", "2020-01-03T12:00:00.1234567Z", "2020-01-03T12:00:00.1234560001Z",
		"2020-01-03T12:00:00+16:00", "2020-01-03T12:00:00-24:00", "2020-01-03T12:00:00+01:60",
	} {
		_, err := decodeLegacyPayments(`[{` + required + `,"created_at":"` + stamp + `"}]`)
		if err == nil || strings.Contains(err.Error(), stamp) {
			t.Errorf("expected redacted created_at error for %q, got %v", stamp, err)
		}
	}
	for _, date := range []string{"0000-01-01", "2021-02-29", "2020-1-02", "private-date-data"} {
		_, err := decodeLegacyPayments(`[{"amount":1,"method":"cash","date":"` + date + `"}]`)
		if err == nil || strings.Contains(err.Error(), date) {
			t.Errorf("expected redacted date error for %q, got %v", date, err)
		}
	}
}
