package database

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"

	"github.com/freefsm-project/freefsm/internal/credentials"
	"github.com/jackc/pgx/v5"
)

type CredentialStatus struct {
	ID       int64  `json:"id"`
	Revision string `json:"revision"`
	State    string `json:"state"`
}

// LegacyCredentialReview binds the operator's knowledge of the historical
// writer and independently known value to an exact, still-current settings row.
type LegacyCredentialReview struct {
	ID               int64  `json:"id"`
	Revision         string `json:"revision"`
	Source           string `json:"source"`
	ExpectedPassword string `json:"expected_password"`
}

type storedCredential struct {
	CredentialStatus
	value string
}

func credentialState(value string) string {
	switch {
	case value == "":
		return "empty"
	case !credentials.CouldBeEnvelope(value):
		return "requires-provenance"
	}
	if _, err := credentials.OpenActive(value); err == nil {
		return "active"
	}
	if _, err := credentials.Open(value); err == nil {
		return "retained-key"
	}
	return "unreadable-envelope"
}

var errCredentialReview = errors.New("credential review does not match the complete current legacy inventory; rerun -credentials inventory and check the independent source")

// A pre-012 installation legitimately lacks the column. A partially present
// SMTP schema or an applied 012 with no column is an unresolved mapping.
func hasCredentialColumn(ctx context.Context, tx pgx.Tx) (bool, error) {
	var password, otherSMTP, ledger, filtered bool
	err := tx.QueryRow(ctx, `SELECT
		EXISTS (SELECT FROM pg_attribute WHERE attrelid=to_regclass('company_settings') AND attname='smtp_password' AND NOT attisdropped),
		EXISTS (SELECT FROM pg_attribute WHERE attrelid=to_regclass('company_settings') AND starts_with(attname::text,'smtp_') AND NOT attisdropped),
		to_regclass('schema_migrations') IS NOT NULL,
		coalesce(row_security_active(to_regclass('company_settings')::oid),false)`).Scan(&password, &otherSMTP, &ledger, &filtered)
	if err != nil {
		return false, errors.New("cannot inspect credential schema; check database access")
	}
	if filtered {
		return false, errors.New("credential checks require unfiltered access to company settings; check row security and role privileges")
	}
	if password {
		return true, nil
	}
	var applied bool
	if ledger {
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM schema_migrations WHERE name='012_smtp_settings')`).Scan(&applied); err != nil {
			return false, errors.New("cannot inspect SMTP migration history; review the installation schema")
		}
	}
	if otherSMTP || applied {
		return false, errors.New("stored SMTP credential mapping is unresolved; restore the original compatible schema before continuing")
	}
	return false, nil
}

// CredentialMaintenance operates on all settings rows, including installations
// predating company_id. No private values or underlying SQL diagnostics are
// returned. The table lock prevents concurrent inserts as well as lost updates.
func (db *DB) CredentialMaintenance(ctx context.Context, action string, reviews []LegacyCredentialReview) ([]CredentialStatus, error) {
	options := pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}
	switch action {
	case "inventory":
	case "migrate", "rotate", "verify-active":
		// The inventory SELECT must take its snapshot after a waiting table
		// lock is granted, regardless of the installation's default isolation.
		options = pgx.TxOptions{IsoLevel: pgx.ReadCommitted}
	default:
		return nil, errors.New("unknown credentials operation")
	}
	pending := make(map[int64]LegacyCredentialReview, len(reviews))
	for _, r := range reviews {
		if _, exists := pending[r.ID]; action != "migrate" || exists || r.Source != "pre-v1-smtp-plaintext" || r.ExpectedPassword == "" || r.Revision == "" {
			return nil, errCredentialReview
		}
		pending[r.ID] = r
	}
	dbFailure := errors.New("credential database operation failed; check database access and retry inventory before continuing")
	tx, err := db.Pool.BeginTx(ctx, options)
	if err != nil {
		return nil, dbFailure
	}
	defer tx.Rollback(context.WithoutCancel(ctx))
	hasColumn, err := hasCredentialColumn(ctx, tx)
	if err != nil {
		return nil, err
	}
	status := []CredentialStatus{}
	if hasColumn {
		if options.AccessMode != pgx.ReadOnly {
			if _, err := tx.Exec(ctx, `LOCK TABLE company_settings IN SHARE ROW EXCLUSIVE MODE`); err != nil {
				return nil, dbFailure
			}
		}
		// PostgreSQL system IDs distinguish separately initialized clusters;
		// database/table OIDs distinguish copies/restores within a cluster.
		// No password hash or other offline password verifier leaves the host.
		rows, err := tx.Query(ctx, `SELECT s.id,concat_ws(':',c.system_identifier,d.oid,s.tableoid,'smtp_password',s.id,s.xmin),s.smtp_password
			FROM company_settings s CROSS JOIN pg_control_system() c
			JOIN pg_database d ON d.datname=current_database() ORDER BY s.id`)
		if err != nil {
			return nil, dbFailure
		}
		records, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (storedCredential, error) {
			var r storedCredential
			err := row.Scan(&r.ID, &r.Revision, &r.value)
			return r, err
		})
		if err != nil {
			return nil, dbFailure
		}
		for i := 1; i < len(records); i++ {
			if records[i-1].ID == records[i].ID {
				return nil, errors.New("duplicate mail settings ID; resolve ambiguous credentials before continuing")
			}
		}
		for i := range records {
			record := &records[i]
			if action == "verify-active" {
				if _, err := credentials.OpenActive(record.value); err != nil {
					return nil, fmt.Errorf("mail settings %d: active-key verification failed; retain original keys and run -credentials inventory before rotation: %w", record.ID, err)
				}
				continue
			}
			record.State = credentialState(record.value)
			if action == "inventory" {
				status = append(status, record.CredentialStatus)
				continue
			}
			if err := maintainCredential(ctx, tx, action, record, pending); err != nil {
				return nil, fmt.Errorf("mail settings %d: %w", record.ID, err)
			}
		}
		if action == "migrate" || action == "rotate" {
			if !credentialInventoryMatches(ctx, tx, records) {
				return nil, errors.New("final credential inventory verification failed; check database access and settings triggers")
			}
		}
	}
	if len(pending) > 0 {
		return nil, errCredentialReview
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, dbFailure
	}
	return status, nil
}

// RETURNING cannot see later trigger effects. Drain deferred triggers and
// compare even untouched rows while the maintenance lock is still held.
func credentialInventoryMatches(ctx context.Context, tx pgx.Tx, expected []storedCredential) bool {
	if _, err := tx.Exec(ctx, `SET CONSTRAINTS ALL IMMEDIATE`); err != nil {
		return false
	}
	rows, err := tx.Query(ctx, `SELECT id, smtp_password FROM company_settings ORDER BY id`)
	if err != nil {
		return false
	}
	defer rows.Close()
	for _, want := range expected {
		var id int64
		var value string
		if !rows.Next() || rows.Scan(&id, &value) != nil || id != want.ID || subtle.ConstantTimeCompare([]byte(value), []byte(want.value)) != 1 {
			return false
		}
	}
	return !rows.Next() && rows.Err() == nil
}

func maintainCredential(ctx context.Context, tx pgx.Tx, action string, r *storedCredential, pending map[int64]LegacyCredentialReview) error {
	var plain string
	switch r.State {
	case "empty", "active":
		return nil
	case "unreadable-envelope":
		// Never reinterpret a malformed, unsupported or key-inaccessible
		// envelope as plaintext, even if explicitly listed in the review.
		return errors.New("unreadable encrypted credential; restore original compatible format and operator keys before retrying")
	case "retained-key":
		if action == "migrate" {
			return nil
		}
		var err error
		plain, err = credentials.Open(r.value)
		if err != nil {
			return err
		}
	case "requires-provenance":
		review, ok := pending[r.ID]
		if action != "migrate" || !ok || review.Revision != r.Revision || subtle.ConstantTimeCompare([]byte(review.ExpectedPassword), []byte(r.value)) != 1 {
			return errCredentialReview
		}
		delete(pending, r.ID)
		plain = r.value
	default:
		return errors.New("unknown credential state; aborting credential maintenance")
	}
	sealed, err := credentials.Seal(plain)
	if err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `UPDATE company_settings SET smtp_password=$2 WHERE id=$1`, r.ID, sealed)
	if err != nil || tag.RowsAffected() != 1 {
		return errors.New("credential update failed; check database access and retry inventory")
	}
	reopened, err := credentials.OpenActive(sealed)
	if err != nil || subtle.ConstantTimeCompare([]byte(plain), []byte(reopened)) != 1 {
		return errors.New("stored credential did not pass lossless active-key verification")
	}
	r.value = sealed
	return nil
}
