package database

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// Match 053 from the first schema with Time Entries. Once 053 is installed
// its index owns the invariant; 085 permits open-ended Voids alongside a clock.
func checkLegacyTimeEntries(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}) error {
	var pending bool
	if err := q.QueryRow(ctx, `SELECT EXISTS(SELECT FROM schema_migrations WHERE name='018_time_entries')
		AND NOT EXISTS(SELECT FROM schema_migrations WHERE name='053_active_time_entry_invariant')`).Scan(&pending); err != nil {
		return errors.New("Time Entry preflight unavailable; check migration ledger and read access")
	}
	if !pending {
		return nil
	}

	// Neither company_id nor job_id existed at 018. A later clock-in is
	// never evidence of an end, even when the two Jobs differ.
	var filtered, ambiguous bool
	if err := q.QueryRow(ctx, `SELECT row_security_active('time_entries'::regclass),
		EXISTS(SELECT FROM time_entries WHERE clock_out IS NULL GROUP BY user_id HAVING count(*)>1)`).
		Scan(&filtered, &ambiguous); err != nil || filtered {
		return errors.New("Time Entry preflight unavailable; check schema and unfiltered read access")
	}
	if ambiguous {
		return errors.New("Time cutover blocked: multiple recorded active entries require explicit Administrator-reviewed historical repair; no end time has been inferred")
	}
	return nil
}
