package database

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

type timeEntryPreflightRows []timeEntryPreflightRow
type timeEntryPreflightRow []bool

func (rows *timeEntryPreflightRows) QueryRow(context.Context, string, ...any) pgx.Row {
	row := (*rows)[0]
	*rows = (*rows)[1:]
	return row
}

func (row timeEntryPreflightRow) Scan(dest ...any) error {
	if len(row) != len(dest) {
		return errors.New("private database detail")
	}
	for i, value := range row {
		*dest[i].(*bool) = value
	}
	return nil
}

func TestLegacyTimeEntryPreflight(t *testing.T) {
	for _, tc := range []struct {
		name string
		rows timeEntryPreflightRows
		want string
	}{
		{"outside legacy window skips inventory", timeEntryPreflightRows{{false}}, ""},
		{"unambiguous", timeEntryPreflightRows{{true}, {false, false}}, ""},
		{"requires review", timeEntryPreflightRows{{true}, {false, true}}, "multiple recorded active entries"},
		{"filtered inventory", timeEntryPreflightRows{{true}, {true, false}}, "unfiltered read access"},
		{"unreadable ledger", timeEntryPreflightRows{nil}, "migration ledger"},
		{"unreadable inventory", timeEntryPreflightRows{{true}, nil}, "unfiltered read access"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := checkLegacyTimeEntries(context.Background(), &tc.rows)
			if len(tc.rows) != 0 || (err == nil) != (tc.want == "") ||
				err != nil && (!strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "private database detail")) {
				t.Fatalf("preflight error=%v, want %q; unread responses=%d", err, tc.want, len(tc.rows))
			}
		})
	}
}
