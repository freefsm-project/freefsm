package database

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestDispatchApprovalScheduleUsesAbsoluteInstants(t *testing.T) {
	const (
		start = "2020-11-01T01:30:00-04:00"
		end   = "2020-11-01T01:15:00-05:00"
		same  = "2020-11-01T05:30:00Z"
		early = "2020-11-01T05:29:59.999999Z"
		late  = "2020-11-01T05:30:00.000001Z"
	)
	for _, tc := range []struct {
		name                                 string
		start, end, arrivalStart, arrivalEnd any
		valid                                bool
	}{
		{"due only", nil, nil, nil, nil, true},
		{"fold without window", start, end, nil, nil, true},
		{"inclusive opening", start, end, same, late, true},
		{"inclusive closing", start, end, early, same, true},
		{"point window", start, end, same, start, true},
		{"missing start", nil, end, nil, nil, false},
		{"missing end", start, nil, nil, nil, false},
		{"equal across offsets", start, same, nil, nil, false},
		{"reversed across fold", end, start, nil, nil, false},
		{"unscheduled window", nil, nil, early, late, false},
		{"missing opening", start, end, nil, late, false},
		{"missing closing", start, end, early, nil, false},
		{"opens too late", start, end, late, end, false},
		{"closes too early", start, end, "2020-11-01T05:00:00Z", early, false},
		{"reversed window", start, end, late, early, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plan, err := json.Marshal(map[string]any{
				"start": tc.start, "end": tc.end,
				"arrival_start": tc.arrivalStart, "arrival_end": tc.arrivalEnd,
				"due_date": "2020-11-02", "assignee_ids": []int64{},
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := validateDispatchPlan(plan); (err == nil) != tc.valid {
				t.Fatalf("want valid=%t, got error %v", tc.valid, err)
			}
		})
	}
}

func TestDispatchApprovalPostgresOffsetLimits(t *testing.T) {
	const plan = `{"start":"2026-01-01T10:00:00Z","end":"2026-01-01T11:00:00Z","arrival_start":null,"arrival_end":null,"due_date":null,"assignee_ids":[]}`
	for _, offset := range []string{"+15:59", "-15:59", "+16:00", "-16:00", "+23:59", "-23:59"} {
		// Shift both endpoints equally so the interval stays ordered.
		raw := json.RawMessage(strings.ReplaceAll(plan, "Z", offset))
		valid := offset == "+15:59" || offset == "-15:59"
		if err := validateDispatchPlan(raw); (err == nil) != valid {
			t.Errorf("offset %s: want valid=%t, got error %v", offset, valid, err)
		}
	}
}

func TestDispatchApprovalRejectsRepeatedDecisions(t *testing.T) {
	const plan = `{"start":null,"end":null,"arrival_start":null,"arrival_end":null,"due_date":null,"assignee_ids":[7],"assignee_\u0069ds":[]}`
	if validateDispatchPlan(json.RawMessage(plan)) == nil {
		t.Fatal("accepted two different assignee lists")
	}
	if validDispatchJSON(json.RawMessage(`{"job":{"assignments":[{"user_id":7,"user_\u0069d":8}]}}`)) {
		t.Fatal("accepted conflicting nested source identities")
	}
	if !validDispatchJSON(json.RawMessage(`{"job":{"assignments":[{"user_id":7},{"user_id":8}],"custom":{"A":1,"a":2}}}`)) {
		t.Fatal("rejected distinct source keys")
	}
}

func TestDispatchApprovalRequiresLosslessInstants(t *testing.T) {
	const plan = `{"start":"2026-01-01T10:00:00.123456000Z","end":"2026-01-01T11:00:00Z","arrival_start":"2026-01-01T09:00:00-01:00","arrival_end":"2026-01-01T10:30:00.999999Z","due_date":null,"assignee_ids":[]}`
	if err := validateDispatchPlan(json.RawMessage(plan)); err != nil {
		t.Fatal(err)
	}
	for _, change := range []struct{ from, to string }{
		{"123456000", "1234560001"},
		{"11:00:00Z", "11:00:00.0000001Z"},
		{"09:00:00-", "09:00:00.0000009-"},
		{"999999Z", "9999999Z"},
	} {
		if validateDispatchPlan(json.RawMessage(strings.Replace(plan, change.from, change.to, 1))) == nil {
			t.Errorf("accepted lossy instant containing %s", change.to)
		}
	}
}
