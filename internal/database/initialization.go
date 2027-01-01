package database

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
)

// freshInitialization records provenance only in an empty installation with the
// workflow cutover available. A truncated historical migration set is not a
// current installer. Never infer provenance from user counts or familiar labels.
// The checkpoint commits with each migration, so a crash preserves both or neither.
func (db *DB) freshInitialization(ctx context.Context, files []string) (*initializationMarker, error) {
	tx, err := db.Pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	marker, err := lockInitializationMarker(ctx, tx)
	if err != nil {
		return nil, err
	}
	if marker != nil {
		current, err := initializationFingerprint(ctx, tx)
		if err != nil || current != marker.checkpoint {
			return nil, err // Changed installations require the normal workflow review.
		}
		return marker, nil
	}
	if !slices.Contains(files, "044_category_status_workflows.up.sql") {
		return nil, nil
	}
	var empty bool
	if err := tx.QueryRow(ctx, `SELECT NOT EXISTS(SELECT 1 FROM schema_migrations) AND NOT EXISTS(
	 SELECT 1 FROM pg_class WHERE relnamespace=current_schema()::regnamespace
	 AND relkind IN ('r','p','v','m','f','S') AND relname <> 'schema_migrations'
	 AND relname <> 'schema_migrations_id_seq')`).Scan(&empty); err != nil {
		return nil, err
	}
	if !empty {
		return nil, nil
	}
	// Start with the only allowed evidence: an empty ledger. Recheck under
	// lock before committing so a concurrent change cannot become a seed.
	hash := sha256.New()
	writeInitializationTable(hash, "schema_migrations", "[]")
	fingerprint := fmt.Sprintf("%x", hash.Sum(nil))
	if _, err := tx.Exec(ctx, `CREATE TABLE schema_initialization (
	 singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton), checkpoint text NOT NULL)`); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO schema_initialization(checkpoint) VALUES($1)`, fingerprint); err != nil {
		return nil, err
	}
	marker, err = lockInitializationMarker(ctx, tx)
	if err != nil {
		return nil, err
	}
	if marker == nil || marker.checkpoint != fingerprint {
		return nil, fmt.Errorf("schema_initialization requires explicit review: initial checkpoint changed")
	}
	if err := marker.checkEvidence(ctx, tx); err != nil {
		return nil, err
	}
	return marker, tx.Commit(ctx)
}

type initializationMarker struct {
	table      string
	checkpoint string
}

// A name alone does not establish installer ownership. Lock the local relation
// before inspecting its definition and every row, and retain the lock through
// the caller's update or drop. An absent marker is normal on historical installs.
func lockInitializationMarker(ctx context.Context, tx pgx.Tx) (*initializationMarker, error) {
	var schema string
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT current_schema(), EXISTS(
		SELECT FROM pg_class WHERE relnamespace=current_schema()::regnamespace
		AND relname='schema_initialization')`).Scan(&schema, &exists); err != nil || !exists {
		return nil, err
	}
	marker := &initializationMarker{table: pgx.Identifier{schema, "schema_initialization"}.Sanitize()}
	if _, err := tx.Exec(ctx, `LOCK TABLE ONLY `+marker.table+` IN ACCESS EXCLUSIVE MODE`); err != nil {
		return nil, fmt.Errorf("lock schema_initialization for review: %w", err)
	}
	var valid bool
	if err := tx.QueryRow(ctx, `SELECT c.relkind='r' AND c.relpersistence='p'
		AND NOT (c.relrowsecurity OR c.relhasrules OR c.relhastriggers OR c.relispartition)
		AND NOT EXISTS (SELECT FROM pg_inherits WHERE c.oid IN (inhrelid,inhparent))
		AND c.relnatts=2
		AND EXISTS (SELECT FROM pg_attribute a JOIN pg_attrdef d ON d.adrelid=a.attrelid AND d.adnum=a.attnum
			WHERE a.attrelid=c.oid AND a.attnum=1 AND a.attname='singleton'
			AND a.atttypid='boolean'::regtype AND a.attnotnull AND a.attgenerated=''
			AND pg_get_expr(d.adbin,d.adrelid)='true')
		AND EXISTS (SELECT FROM pg_attribute WHERE attrelid=c.oid AND attnum=2 AND attname='checkpoint'
			AND atttypid='text'::regtype AND attnotnull AND NOT atthasdef)
		AND EXISTS (SELECT FROM pg_constraint WHERE conrelid=c.oid AND contype='p'
			AND conkey=ARRAY[1]::smallint[] AND NOT condeferrable)
		AND EXISTS (SELECT FROM pg_constraint WHERE conrelid=c.oid AND contype='c'
			AND convalidated AND pg_get_expr(conbin,conrelid) IN ('singleton','"singleton"'))
		AND (SELECT count(*) FROM pg_constraint WHERE conrelid=c.oid AND contype <> 'n')=2
		FROM pg_class c WHERE c.oid=$1::text::regclass`, marker.table).Scan(&valid); err != nil {
		return nil, fmt.Errorf("inspect schema_initialization: %w", err)
	}
	if !valid {
		return nil, fmt.Errorf("schema_initialization requires explicit review: unexpected marker definition")
	}
	if err := tx.QueryRow(ctx, `SELECT count(*)=1 AND bool_and(singleton AND checkpoint COLLATE "C" ~ '^[0-9a-f]{64}$'),
		coalesce(min(checkpoint),'') FROM ONLY `+marker.table).Scan(&valid, &marker.checkpoint); err != nil {
		return nil, fmt.Errorf("read schema_initialization: %w", err)
	}
	if !valid {
		return nil, fmt.Errorf("schema_initialization requires explicit review: expected one true singleton with a valid checkpoint")
	}
	return marker, nil
}

// Keep the preceding checkpoint in memory as well as in the durable marker.
// A concurrent replacement must not authorize a different set of seed rows.
func (expected *initializationMarker) lockCheckpoint(ctx context.Context, tx pgx.Tx) error {
	marker, err := lockInitializationMarker(ctx, tx)
	if err != nil {
		return err
	}
	if marker == nil || *marker != *expected {
		return fmt.Errorf("workflow review required: schema_initialization checkpoint changed")
	}
	return nil
}

func (expected *initializationMarker) recheck(ctx context.Context, tx pgx.Tx) error {
	if err := expected.lockCheckpoint(ctx, tx); err != nil {
		return err
	}
	return expected.checkEvidence(ctx, tx)
}

func (expected *initializationMarker) checkEvidence(ctx context.Context, tx pgx.Tx) error {
	tables, err := initializationTables(ctx, tx)
	if err != nil {
		return err
	}
	// Follow tenancy's company-first order. Hold writer exclusion through
	// migration SQL and checkpointing; take a new snapshot after any wait.
	locks := make([]string, 0, len(tables))
	if slices.Contains(tables, "companies") {
		locks = append(locks, "companies")
	}
	for _, table := range tables {
		if table != "companies" {
			locks = append(locks, pgx.Identifier{table}.Sanitize())
		}
	}
	if _, err := tx.Exec(ctx, `LOCK TABLE `+strings.Join(locks, ",")+` IN SHARE ROW EXCLUSIVE MODE`); err != nil {
		return fmt.Errorf("lock initialization evidence: %w", err)
	}
	current, err := initializationFingerprint(ctx, tx)
	if err != nil {
		return err
	}
	if current != expected.checkpoint {
		return fmt.Errorf("workflow review required: initialization evidence changed since the previous checkpoint")
	}
	return nil
}

func (expected *initializationMarker) advance(ctx context.Context, tx pgx.Tx) error {
	if err := expected.lockCheckpoint(ctx, tx); err != nil {
		return err
	}
	fingerprint, err := initializationFingerprint(ctx, tx)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE `+expected.table+` SET checkpoint=$1 WHERE singleton`, fingerprint); err != nil {
		return err
	}
	expected.checkpoint = fingerprint
	return nil
}

func dropInitializationMarker(ctx context.Context, tx pgx.Tx) error {
	marker, err := lockInitializationMarker(ctx, tx)
	if err != nil || marker == nil {
		return err
	}
	_, err = tx.Exec(ctx, `DROP TABLE `+marker.table)
	return err
}

func initializationTables(ctx context.Context, tx pgx.Tx) ([]string, error) {
	rows, err := tx.Query(ctx, `SELECT tablename FROM pg_tables WHERE schemaname=current_schema()
	 AND tablename <> 'schema_initialization' ORDER BY tablename`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// Initial seeds are small. Hash all recorded rows (including migration history
// and grants), rather than guessing whether customized rows still look fresh.
// The temporary provenance table is removed atomically at workflow cutover.
func initializationFingerprint(ctx context.Context, tx pgx.Tx) (string, error) {
	tables, err := initializationTables(ctx, tx)
	if err != nil {
		return "", err
	}
	hash := sha256.New()
	for _, table := range tables {
		var data string
		if err := tx.QueryRow(ctx, `SELECT coalesce(jsonb_agg(row ORDER BY row::text)::text,'[]') FROM
		 (SELECT to_jsonb(t) AS row FROM `+pgx.Identifier{table}.Sanitize()+` t) data`).Scan(&data); err != nil {
			return "", err
		}
		writeInitializationTable(hash, table, data)
	}
	return fmt.Sprintf("%x", hash.Sum(nil)), nil
}

func writeInitializationTable(hash io.Writer, table, data string) {
	fmt.Fprintf(hash, "%s\x00%s\x00", table, data)
}
