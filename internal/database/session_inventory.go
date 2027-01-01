package database

import (
	"context"
	"crypto/sha256"
	"errors"

	"github.com/jackc/pgx/v5"
)

const mobileSessionsMigration = "052_mobile_sessions.up.sql"

type sessionInventoryReader interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

// A missing row can be captured at 052. An existing row must already be
// exact, even when one of the recorded values is NULL.
const sessionInventoryConflict = `
	GROUP BY s.id
	HAVING count(i.session_id)<>1 OR bool_or(
		i.user_id IS DISTINCT FROM s.user_id
		OR i.recorded_issue_time IS DISTINCT FROM s.created_at
		OR i.recorded_expiry IS DISTINCT FROM s.expires_at
		OR i.recorded_kind IS NOT NULL
		OR i.recorded_last_use_time IS NOT NULL
		OR i.recorded_revocation IS NOT NULL
		OR i.disposition IS DISTINCT FROM 'review-required')`

var errSessionInventoryConflict = errors.New("missing or conflicting pre-052 session evidence; review against verified source records before retrying")
var errSessionInventoryVisibility = errors.New("row security prevents complete pre-052 session inventory; retry with full visibility")

// Stop known conflicts before earlier migrations commit. Once 052 has run,
// mobile activity, expiry and revocation can legitimately diverge from history.
func preflightSessionInventory(ctx context.Context, q sessionInventoryReader) error {
	var pending, inventory, filtered bool
	if err := q.QueryRow(ctx, `SELECT
		NOT EXISTS(SELECT FROM schema_migrations WHERE name='052_mobile_sessions')
		AND to_regclass('sessions') IS NOT NULL,
		to_regclass('session_upgrade_inventory') IS NOT NULL,
		coalesce(row_security_active(to_regclass('sessions')),false)
		OR coalesce(row_security_active(to_regclass('session_upgrade_inventory')),false)`).Scan(&pending, &inventory, &filtered); err != nil || !pending {
		return err
	}
	if filtered {
		return errSessionInventoryVisibility
	}
	if !inventory {
		return nil
	}
	var conflict bool
	if err := q.QueryRow(ctx, `SELECT EXISTS(SELECT FROM sessions s
		JOIN session_upgrade_inventory i ON i.session_id=s.id`+sessionInventoryConflict+`)`).Scan(&conflict); err != nil {
		return err
	}
	if conflict {
		return errSessionInventoryConflict
	}
	return nil
}

// Stream only the four original facts in primary key order. JSON preserves
// NULLs and timestamp precision; each array occupies exactly one line.
func fingerprintSessionSource(ctx context.Context, tx pgx.Tx) (string, error) {
	rows, err := tx.Query(ctx, `SELECT json_build_array(id,user_id,created_at,expires_at)::text
		FROM sessions ORDER BY id`)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	hash := sha256.New()
	for rows.Next() {
		var facts string
		if err := rows.Scan(&facts); err != nil {
			return "", err
		}
		hash.Write([]byte(facts))
		hash.Write([]byte{'\n'})
	}
	return string(hash.Sum(nil)), rows.Err()
}

func captureSessionInventory(ctx context.Context, tx pgx.Tx) (string, error) {
	// Acquire 052's eventual lock before reading sessions. The following
	// READ COMMITTED statement sees writers that committed during the wait.
	// Fail if a row policy would silently hide part of the source or inventory.
	if _, err := tx.Exec(ctx, `SET LOCAL row_security = off;
		LOCK TABLE sessions IN ACCESS EXCLUSIVE MODE;
		CREATE TABLE IF NOT EXISTS session_upgrade_inventory (
			session_id bigint PRIMARY KEY,user_id bigint,recorded_kind text,
			recorded_issue_time timestamptz,recorded_last_use_time timestamptz,
			recorded_expiry timestamptz,recorded_revocation timestamptz,disposition text NOT NULL);
		LOCK TABLE session_upgrade_inventory IN ACCESS EXCLUSIVE MODE`); err != nil {
		return "", err
	}
	expected, err := fingerprintSessionSource(ctx, tx)
	if err != nil {
		return "", err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO session_upgrade_inventory
			(session_id,user_id,recorded_kind,recorded_issue_time,recorded_last_use_time,
			 recorded_expiry,recorded_revocation,disposition)
		SELECT id,user_id,NULL,created_at,NULL,expires_at,NULL,'review-required'
		FROM sessions s
		WHERE NOT EXISTS(SELECT FROM session_upgrade_inventory i WHERE i.session_id=s.id)`); err != nil {
		return "", err
	}
	return expected, verifySessionInventory(ctx, tx, expected)
}

// Check stored facts before the backfill and again after checkpoint triggers.
// Compare against the locked original, never the new defaults or last_used_at.
func verifySessionInventory(ctx context.Context, tx pgx.Tx, expected string) error {
	actual, err := fingerprintSessionSource(ctx, tx)
	if err != nil {
		return err
	}
	if actual != expected {
		return errSessionInventoryConflict
	}
	var conflict bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(
		SELECT FROM sessions s
		LEFT JOIN session_upgrade_inventory i ON i.session_id=s.id`+sessionInventoryConflict+`
	)`).Scan(&conflict); err != nil {
		return err
	}
	if conflict {
		return errSessionInventoryConflict
	}
	return nil
}
