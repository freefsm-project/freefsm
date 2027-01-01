package authorization

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestLegacySubtasksPreservePositionsAndUnknownAttribution(t *testing.T) {
	got, err := decodeLegacySubtasks(json.RawMessage(`[
		{"title":" Repeat ","completed":true},
		{"title":" Repeat ","completed":false,"sort_order":0},
		{"title":"Last","completed":false,"sort_order":2147483647},
		{"title":"First","completed":true,"sort_order":-2147483648}
	]`))
	want := []Subtask{
		{Title: " Repeat ", Completed: true},
		{Title: " Repeat "},
		{Title: "Last", SortOrder: 2147483647},
		{Title: "First", Completed: true, SortOrder: -2147483648},
	}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("decoded legacy baseline: %+v, %v", got, err)
	}
}

func TestLegacySubtasksRejectWholeAmbiguousSnapshot(t *testing.T) {
	for _, tc := range []struct {
		row string
		err error
	}{
		{`{"title":"B","completed":true,"sort_order":2147483648}`, ErrSubtaskInvalid},
		{`{"title":"B","completed":true,"sort_order":-2147483649}`, ErrSubtaskInvalid},
		{`{"title":"B","completed":true,"sort_order":null}`, ErrSubtaskInvalid},
		{`{"title":"B","completed":null}`, ErrSubtaskInvalid},
		{`{"title":"B"}`, ErrSubtaskInvalid},
		{`{"title":"B","completed":true,"id":"old"}`, ErrSubtaskReview},
		{`{"title":"B","completed":true,"completion_actor":42}`, ErrSubtaskReview},
	} {
		got, err := decodeLegacySubtasks(json.RawMessage(`[{"title":"A","completed":true},` + tc.row + `]`))
		if err != tc.err || got != nil {
			t.Errorf("row %s: got %+v, %v; want no rows, %v", tc.row, got, err, tc.err)
		}
	}
}
