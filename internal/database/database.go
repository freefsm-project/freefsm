package database

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/freefsm-project/freefsm/internal/customfields"
	"github.com/freefsm-project/freefsm/internal/services"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type DB struct {
	Pool *pgxpool.Pool
}

func Connect(ctx context.Context, dsn string) (*DB, error) {
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return nil, fmt.Errorf("connect: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		return nil, fmt.Errorf("ping: %w", err)
	}
	return &DB{Pool: pool}, nil
}

func (db *DB) Close() {
	db.Pool.Close()
}

func (db *DB) Migrate(ctx context.Context, migrationsFS fs.FS) error {
	entries, err := fs.ReadDir(migrationsFS, ".")
	if err != nil {
		return fmt.Errorf("read migrations: %w", err)
	}

	var files []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".up.sql") {
			files = append(files, e.Name())
		}
	}
	sort.Strings(files)
	if err := checkCommentOwnership(ctx, db.Pool); err != nil {
		return err
	}
	if err := checkFileOwnership(ctx, db.Pool); err != nil {
		return err
	}
	var associationReview *AssetAssociationReview
	for _, f := range files {
		if f != "076_asset_associations.up.sql" {
			continue
		}
		var migrationsExist, applied bool
		if err := db.Pool.QueryRow(ctx, `SELECT to_regclass('schema_migrations') IS NOT NULL`).Scan(&migrationsExist); err != nil {
			return err
		}
		if migrationsExist {
			if err := db.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE name='076_asset_associations')`).Scan(&applied); err != nil {
				return err
			}
		}
		if !applied {
			inventory, err := db.AssetAssociationPreflight(ctx)
			if err != nil {
				return err
			}
			review, err := loadAssetAssociationReview(inventory)
			if err != nil {
				return err
			}
			associationReview = &review
		}
	}
	// Asset review is checked before any older migration can change its evidence.
	var assetReview *AssetIdentityReview
	for _, f := range files {
		if f != "073_asset_identity.up.sql" {
			continue
		}
		var applied bool
		var migrationsExist bool
		if err := db.Pool.QueryRow(ctx, `SELECT to_regclass('schema_migrations') IS NOT NULL`).Scan(&migrationsExist); err != nil {
			return err
		}
		if migrationsExist {
			if err := db.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE name='073_asset_identity')`).Scan(&applied); err != nil {
				return err
			}
		}
		if !applied {
			inventory, err := db.AssetIdentityPreflight(ctx)
			if err != nil {
				return err
			}
			review, err := loadAssetIdentityReview(inventory)
			if err != nil {
				return err
			}
			assetReview = &review
		}
	}
	// Run before any earlier migration can clean up legacy polymorphic links.
	for _, f := range files {
		if f == "059_vocabulary.up.sql" {
			findings, err := db.VocabularyPreflight(ctx)
			if err != nil {
				return fmt.Errorf("vocabulary preflight: %w", err)
			}
			if len(findings) != 0 {
				return fmt.Errorf("vocabulary preflight requires explicit review: %s", strings.Join(findings, "; "))
			}
		}
	}

	if err := db.ensureMigrationsTable(ctx); err != nil {
		return fmt.Errorf("ensure migrations table: %w", err)
	}
	if slices.Contains(files, mobileSessionsMigration) {
		if err := preflightSessionInventory(ctx, db.Pool); err != nil {
			return fmt.Errorf("session classification inventory: %w", err)
		}
	}
	if slices.Contains(files, "042_normalized_invoice_settlement.up.sql") || slices.Contains(files, "053_active_time_entry_invariant.up.sql") {
		if err := checkLegacyTimeEntries(ctx, db.Pool); err != nil {
			return err
		}
	}
	if slices.Contains(files, "042_normalized_invoice_settlement.up.sql") {
		var pending bool
		if err := db.Pool.QueryRow(ctx, `SELECT NOT EXISTS(SELECT FROM schema_migrations WHERE name='042_normalized_invoice_settlement')`).Scan(&pending); err != nil {
			return err
		}
		if pending {
			if err := checkSettlementStaging(ctx, db.Pool); err != nil {
				return err
			}
		}
	}
	if err := checkInstalledAuthorizationGrants(ctx, db.Pool); err != nil {
		return err
	}
	initialization, err := db.freshInitialization(ctx, files)
	if err != nil {
		return err
	}
	fresh := initialization != nil
	var reviewed *WorkflowPreflight
	if !fresh {
		for _, file := range files {
			if file != "044_category_status_workflows.up.sql" {
				continue
			}
			var pending bool
			if err := db.Pool.QueryRow(ctx, `SELECT NOT EXISTS(SELECT 1 FROM schema_migrations WHERE name='044_category_status_workflows')`).Scan(&pending); err != nil {
				return err
			}
			if !pending {
				if err := checkInstalledVoidSettlement(ctx, db.Pool); err != nil {
					return err
				}
			} else {
				inventory, err := db.WorkflowPreflight(ctx)
				if err != nil {
					return err
				}
				reviewed, err = reviewInstalledWorkflow(ctx, db.Pool, inventory, files)
				if err != nil {
					return err
				}
			}
		}
	}

	for _, f := range files {
		name := strings.TrimSuffix(f, ".up.sql")
		var applied bool
		err := db.Pool.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE name = $1)", name).Scan(&applied)
		if err != nil {
			return fmt.Errorf("check migration %s: %w", name, err)
		}
		if applied {
			continue
		}
		content, err := fs.ReadFile(migrationsFS, f)
		if err != nil {
			return fmt.Errorf("read migration %s: %w", f, err)
		}

		// The ledger read precedes cutover locks. Each post-lock recheck must
		// see writers that committed while we waited, even on installations
		// whose session default would pin the ledger read's snapshot.
		tx, err := db.Pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
		if err != nil {
			return fmt.Errorf("begin tx: %w", err)
		}

		if fresh && f <= "044_category_status_workflows.up.sql" {
			if err := initialization.recheck(ctx, tx); err != nil {
				tx.Rollback(ctx)
				return fmt.Errorf("initialization before %s: %w", name, err)
			}
		}

		// Snapshot the actual history before any cutover SQL. Historical ledgers
		// can have gaps and different columns; retain every field, including
		// applied_at when present, without assuming a particular ledger shape.
		const ledgerRows = `ARRAY(SELECT to_jsonb(m)::text FROM schema_migrations AS m)`
		var inherited []string
		if err := tx.QueryRow(ctx, `SELECT `+ledgerRows).Scan(&inherited); err != nil {
			tx.Rollback(ctx)
			return fmt.Errorf("record migration %s: read inherited ledger: %w", name, err)
		}

		// Carry the reviewed-cutover marker through legacy seed migrations too.
		// Missing canonical slots are created by 044, not as unreviewed legacy
		// definitions between inventory and cutover.
		if reviewed != nil && f <= "044_category_status_workflows.up.sql" {
			mapping, err := json.Marshal(reviewed.Mappings)
			if err != nil {
				tx.Rollback(ctx)
				return err
			}
			if _, err = tx.Exec(ctx, `SELECT set_config('freefsm.workflow_review',$1,true)`, string(mapping)); err != nil {
				tx.Rollback(ctx)
				return err
			}
		}
		var expectedSettlement settlementFingerprint
		if f == "042_normalized_invoice_settlement.up.sql" {
			// Tenancy locks Companies first, then tenant tables (including
			// Invoices) in stable order through both review and JSON cutover.
			if err := db.materializeLegacyTenancy(ctx, tx); err != nil {
				tx.Rollback(ctx)
				return fmt.Errorf("settlement migration tenancy: %w", err)
			}
			if reviewed != nil {
				if err := checkReviewedVoidSettlement(ctx, tx, *reviewed); err != nil {
					tx.Rollback(ctx)
					return err
				}
			}
			if err := db.preflightSettlement(ctx, tx); err != nil {
				tx.Rollback(ctx)
				return fmt.Errorf("settlement migration preflight: %w", err)
			}
			expectedSettlement, err = fingerprintSettlement(ctx, tx, stagedSettlementFacts)
			if err != nil {
				tx.Rollback(ctx)
				return fmt.Errorf("settlement migration source: %w", err)
			}
		}
		if f == "043_estimate_invoice_conversion.up.sql" || f == "058_comment_threads.up.sql" {
			if err := lockAndCheckCommentOwnership(ctx, tx); err != nil {
				tx.Rollback(ctx)
				return err
			}
		}
		if f == "043_estimate_invoice_conversion.up.sql" {
			// The Comment check already locked companies, users and all six parents.
			if _, err := tx.Exec(ctx, `LOCK TABLE files IN ACCESS EXCLUSIVE MODE`); err != nil {
				tx.Rollback(ctx)
				return fmt.Errorf("File ownership preflight: lock files: %w", err)
			}
			if err := checkFileOwnership(ctx, tx); err != nil {
				tx.Rollback(ctx)
				return err
			}
		}
		if f == "044_category_status_workflows.up.sql" {
			if err := preflightWorkflow(ctx, tx, fresh, reviewed); err != nil {
				tx.Rollback(ctx)
				return fmt.Errorf("workflow migration preflight: %w", err)
			}
		}

		if f == "058_typed_custom_fields.up.sql" {
			if err := customfields.Preflight(ctx, tx); err != nil {
				tx.Rollback(ctx)
				return err
			}
		}
		var expectedSessions string
		if f == mobileSessionsMigration {
			expectedSessions, err = captureSessionInventory(ctx, tx)
			if err != nil {
				tx.Rollback(ctx)
				return fmt.Errorf("session classification inventory: %w", err)
			}
		}
		if f == "073_asset_identity.up.sql" && assetReview != nil {
			if _, err := tx.Exec(ctx, `LOCK TABLE assets,jobs,locations IN ACCESS EXCLUSIVE MODE`); err != nil {
				tx.Rollback(ctx)
				return err
			}
			inventory, err := assetIdentityInventory(ctx, tx)
			if err != nil || inventory.Snapshot != assetReview.Snapshot {
				tx.Rollback(ctx)
				return fmt.Errorf("Asset identity review became stale before cutover: %v", err)
			}
			data, err := json.Marshal(assetReview)
			if err != nil {
				tx.Rollback(ctx)
				return err
			}
			if _, err = tx.Exec(ctx, `SELECT set_config('freefsm.asset_review',$1,true)`, string(data)); err != nil {
				tx.Rollback(ctx)
				return err
			}
		}
		if associationReview != nil && (f == "074_job_planning.up.sql" || f == "076_asset_associations.up.sql") {
			if _, err := tx.Exec(ctx, `LOCK TABLE assets,jobs IN ACCESS EXCLUSIVE MODE`); err != nil {
				tx.Rollback(ctx)
				return err
			}
			inventory, err := assetAssociationInventory(ctx, tx)
			if err != nil || inventory.Snapshot != associationReview.cutoverSnapshot {
				tx.Rollback(ctx)
				return fmt.Errorf("Asset association review became stale before cutover: %v", err)
			}
			data, err := json.Marshal(associationReview)
			if err != nil {
				tx.Rollback(ctx)
				return err
			}
			if _, err = tx.Exec(ctx, `SELECT set_config('freefsm.asset_association_review',$1,true)`, string(data)); err != nil {
				tx.Rollback(ctx)
				return err
			}
		}
		if f == "076_job_dispatch.up.sql" {
			if err := preflightDispatch(ctx, tx); err != nil {
				tx.Rollback(ctx)
				return fmt.Errorf("execute migration %s: %w", f, err)
			}
		}
		if f == "046_tag_ownership.up.sql" {
			if err := lockAndCheckTagOwnership046(ctx, tx); err != nil {
				tx.Rollback(ctx)
				return fmt.Errorf("046_tag_ownership vocabulary preflight: %w", err)
			}
		}
		if _, err := tx.Exec(ctx, string(content)); err != nil {
			tx.Rollback(ctx)
			return fmt.Errorf("execute migration %s: %w", f, err)
		}

		// A BEFORE INSERT trigger can silently skip or rewrite a ledger entry.
		// Never commit the migration without its matching checkpoint.
		var recorded, checkpoint string
		if err := tx.QueryRow(ctx, `INSERT INTO schema_migrations AS m (name) VALUES ($1)
			RETURNING m.name, to_jsonb(m)::text`, name).Scan(&recorded, &checkpoint); err != nil {
			tx.Rollback(ctx)
			return fmt.Errorf("record migration %s: %w", name, err)
		}
		if recorded != name {
			tx.Rollback(ctx)
			return fmt.Errorf("record migration %s: migration ledger returned a different name", name)
		}
		if f == "044_category_status_workflows.up.sql" {
			if err := dropInitializationMarker(ctx, tx); err != nil {
				tx.Rollback(ctx)
				return err
			}
		} else if fresh && f < "044_category_status_workflows.up.sql" {
			if err := initialization.advance(ctx, tx); err != nil {
				tx.Rollback(ctx)
				return err
			}
		}

		// Fire deferred constraint triggers before checking the final ledger row.
		if _, err := tx.Exec(ctx, `SET CONSTRAINTS ALL IMMEDIATE`); err != nil {
			tx.Rollback(ctx)
			return fmt.Errorf("record migration %s: flush deferred constraints: %w", name, err)
		}
		// RETURNING precedes AFTER triggers. The only allowed change is the
		// exact returned row, even when a trigger touches another checkpoint.
		var actual []string
		if err := tx.QueryRow(ctx, `SELECT name, `+ledgerRows+` FROM schema_migrations WHERE name=$1`, name).Scan(&recorded, &actual); err != nil {
			tx.Rollback(ctx)
			return fmt.Errorf("record migration %s: verify checkpoint: %w", name, err)
		}
		if recorded != name {
			tx.Rollback(ctx)
			return fmt.Errorf("record migration %s: migration ledger stored a different name", name)
		}
		expected := append(inherited, checkpoint)
		slices.Sort(expected)
		slices.Sort(actual)
		if !slices.Equal(actual, expected) {
			tx.Rollback(ctx)
			return fmt.Errorf("record migration %s: verify checkpoint: unexpected migration ledger changes", name)
		}
		if f == "042_normalized_invoice_settlement.up.sql" {
			if err := verifyConvertedSettlement(ctx, tx, expectedSettlement); err != nil {
				tx.Rollback(ctx)
				return fmt.Errorf("settlement migration reconciliation: %w", err)
			}
		}
		if f == mobileSessionsMigration {
			if err := verifySessionInventory(ctx, tx, expectedSessions); err != nil {
				tx.Rollback(ctx)
				return fmt.Errorf("session classification inventory: %w", err)
			}
		}
		if err := tx.Commit(ctx); err != nil {
			return fmt.Errorf("commit migration %s: %w", f, err)
		}
	}

	// Admission must use the installed relationships, not a snapshot taken
	// before the first migration or a previous ownership checkpoint.
	if err := checkCommentOwnership(ctx, db.Pool); err != nil {
		return err
	}
	if err := checkFileOwnership(ctx, db.Pool); err != nil {
		return err
	}
	return checkInstalledAuthorizationGrants(ctx, db.Pool)
}

// Frozen at 041: 021 added ownership to existing tables; 022–026, 034
// (layouts) and 040 created additional owners. Keep the lock order stable.
var legacyTenantTables = []string{
	"activity_logs", "asset_statuses", "asset_types", "assets", "comments",
	"company_settings", "custom_field_definitions", "customer_contacts", "customers",
	"dashboard_layouts", "estimates", "files", "invitation_tokens", "invoices",
	"items", "jobs", "locations", "password_reset_tokens", "projects",
	"status_workflows", "statuses", "tag_links", "tags", "time_entries", "users",
}

func (db *DB) materializeLegacyTenancy(ctx context.Context, tx pgx.Tx) error {
	// The rechecks and 042 SQL also use unqualified names. Require those to
	// resolve to the same ordinary application tables as our qualified writes.
	tables := append([]string{"companies"}, legacyTenantTables...)
	var schema, invalid string
	if err := tx.QueryRow(ctx, `SELECT current_schema(), COALESCE((
		SELECT expected FROM unnest($1::text[]) AS names(expected)
		WHERE NOT EXISTS (
			SELECT FROM pg_catalog.pg_class c
			JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace
			WHERE n.nspname=current_schema() AND c.relname=expected
				AND c.relkind='r' AND c.relpersistence='p' AND pg_catalog.pg_table_is_visible(c.oid)
				AND NOT EXISTS (SELECT FROM pg_catalog.pg_depend d
					WHERE d.classid='pg_catalog.pg_class'::regclass AND d.objid=c.oid AND d.deptype='e')
		) LIMIT 1), '')`, tables).Scan(&schema, &invalid); err != nil {
		return fmt.Errorf("resolve legacy tenancy tables: %w", err)
	}
	if invalid != "" {
		return fmt.Errorf("missing, shadowed or unsupported legacy tenancy table: %s", invalid)
	}
	for _, table := range tables {
		if _, err := tx.Exec(ctx, `LOCK TABLE ONLY `+pgx.Identifier{schema, table}.Sanitize()+` IN ACCESS EXCLUSIVE MODE`); err != nil {
			return fmt.Errorf("lock tenant-owned table %s: %w", table, err)
		}
	}

	// Recheck after the company-first locks, before 042 fills any nulls.
	if err := checkCommentOwnership(ctx, tx); err != nil {
		return err
	}
	if err := checkFileOwnership(ctx, tx); err != nil {
		return err
	}
	// 021 added company_id, so time_entries is locked through 042 commit.
	if err := checkLegacyTimeEntries(ctx, tx); err != nil {
		return err
	}
	var companyCount int64
	companies := pgx.Identifier{schema, "companies"}.Sanitize()
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM ONLY `+companies).Scan(&companyCount); err != nil {
		return fmt.Errorf("count companies: %w", err)
	}
	nullCounts, err := tenantNullCompanyCounts(ctx, tx, schema)
	if err != nil {
		return err
	}
	if companyCount > 1 && len(nullCounts) > 0 {
		return fmt.Errorf("ambiguous tenant ownership with %d companies: %s", companyCount, strings.Join(nullCounts, ", "))
	}

	var companyID int64
	if companyCount == 0 {
		var name string
		if err := tx.QueryRow(ctx, `SELECT coalesce(
			CASE WHEN count(*)=1 THEN max(nullif(trim(business_name),'')) END,
			'FreeFSM') FROM ONLY `+pgx.Identifier{schema, "company_settings"}.Sanitize()).Scan(&name); err != nil {
			return fmt.Errorf("derive legacy company name: %w", err)
		}
		// The companies table is locked and empty, making this stable slug collision-free.
		if err := tx.QueryRow(ctx, `INSERT INTO `+companies+`(name,slug) VALUES($1,'legacy') RETURNING id`, name).Scan(&companyID); err != nil {
			return fmt.Errorf("create legacy company: %w", err)
		}
	} else if companyCount == 1 {
		if err := tx.QueryRow(ctx, `SELECT id FROM ONLY `+companies).Scan(&companyID); err != nil {
			return fmt.Errorf("select company: %w", err)
		}
	}

	if companyCount <= 1 {
		for _, table := range legacyTenantTables {
			query := `UPDATE ONLY ` + pgx.Identifier{schema, table}.Sanitize() + ` SET company_id=$1 WHERE company_id IS NULL`
			if _, err := tx.Exec(ctx, query, companyID); err != nil {
				return fmt.Errorf("backfill %s.company_id: %w", table, err)
			}
		}
	}
	remaining, err := tenantNullCompanyCounts(ctx, tx, schema)
	if err != nil {
		return err
	}
	if len(remaining) > 0 {
		return fmt.Errorf("tenant ownership remains missing: %s", strings.Join(remaining, ", "))
	}
	return nil
}

func tenantNullCompanyCounts(ctx context.Context, tx pgx.Tx, schema string) ([]string, error) {
	var diagnostics []string
	for _, table := range legacyTenantTables {
		var count int64
		query := `SELECT count(*) FROM ONLY ` + pgx.Identifier{schema, table}.Sanitize() + ` WHERE company_id IS NULL`
		if err := tx.QueryRow(ctx, query).Scan(&count); err != nil {
			return nil, fmt.Errorf("count missing ownership in %s: %w", table, err)
		}
		if count > 0 {
			diagnostics = append(diagnostics, fmt.Sprintf("%s=%d", table, count))
		}
	}
	return diagnostics, nil
}

// 042 drops both relations in the transaction that creates them. Any visible
// relation with either name (including a temporary shadow) is unrelated.
func checkSettlementStaging(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}) error {
	var conflict string
	if err := q.QueryRow(ctx, `SELECT CASE
		WHEN to_regclass('settlement_migration_invoice_totals') IS NOT NULL THEN 'settlement_migration_invoice_totals'
		WHEN to_regclass('settlement_migration_payments') IS NOT NULL THEN 'settlement_migration_payments'
		ELSE '' END`).Scan(&conflict); err != nil {
		return err
	}
	if conflict != "" {
		return fmt.Errorf("pending 042_normalized_invoice_settlement conflicts with existing relation %s", conflict)
	}
	return nil
}

// preflightSettlement computes totals with the same canonical Money implementation
// used by invoice writes. SQL must not approximate line-item rounding or tax rules.
func (db *DB) preflightSettlement(ctx context.Context, tx pgx.Tx) error {
	if err := checkSettlementStaging(ctx, tx); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `CREATE TABLE settlement_migration_invoice_totals (
		invoice_id BIGINT PRIMARY KEY REFERENCES invoices(id) ON DELETE CASCADE,
		total_cents BIGINT NOT NULL CHECK(total_cents >= 0))`); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `CREATE TABLE settlement_migration_payments (
		invoice_id BIGINT NOT NULL REFERENCES invoices(id) ON DELETE CASCADE, ordinal INTEGER NOT NULL,
		amount_cents BIGINT NOT NULL CHECK(amount_cents > 0), method TEXT NOT NULL, received_date DATE NOT NULL,
		reference TEXT NOT NULL, notes TEXT NOT NULL, legacy_id TEXT NOT NULL, source JSONB NOT NULL,
		actor_id BIGINT, created_at TIMESTAMPTZ, PRIMARY KEY(invoice_id,ordinal))`); err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `SELECT id, line_items::text, tax_rate::text, payments::text FROM invoices ORDER BY id`)
	if err != nil {
		return err
	}
	type legacyInvoice struct {
		id                           int64
		lineItems, taxRate, payments string
	}
	var invoices []legacyInvoice
	for rows.Next() {
		var invoice legacyInvoice
		if err := rows.Scan(&invoice.id, &invoice.lineItems, &invoice.taxRate, &invoice.payments); err != nil {
			return err
		}
		invoices = append(invoices, invoice)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()
	for _, invoice := range invoices {
		items, err := services.DecodeLineItems(invoice.lineItems)
		if err != nil {
			return fmt.Errorf("invoice %d line items: %w", invoice.id, err)
		}
		totals, err := services.CalculateTotals(items, invoice.taxRate)
		if err != nil {
			return fmt.Errorf("invoice %d total: %w", invoice.id, err)
		}
		if totals.Total.MinorUnits() < 0 {
			return fmt.Errorf("invoice %d has negative total", invoice.id)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO settlement_migration_invoice_totals(invoice_id,total_cents) VALUES($1,$2)`, invoice.id, totals.Total.MinorUnits()); err != nil {
			return err
		}
		payments, err := decodeLegacyPayments(invoice.payments)
		if err != nil {
			return fmt.Errorf("invoice %d payments: %w", invoice.id, err)
		}
		for ordinal, payment := range payments {
			if payment.amountCents <= 0 {
				return fmt.Errorf("invoice %d payment %d has invalid amount", invoice.id, ordinal+1)
			}
			if !contains([]string{"cash", "check", "credit_card", "transfer", "other"}, payment.method) {
				return fmt.Errorf("invoice %d payment %d has unknown method", invoice.id, ordinal+1)
			}
			if _, err = tx.Exec(ctx, `INSERT INTO settlement_migration_payments VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`, invoice.id, ordinal+1, payment.amountCents, payment.method, payment.date, payment.reference, payment.notes, payment.id, payment.source, payment.actorID, payment.createdAt); err != nil {
				return err
			}
		}
	}
	return nil
}

type legacyPayment struct {
	id, method, reference, notes string
	date                         time.Time
	amountCents                  int64
	source                       json.RawMessage
	actorID                      *int64
	createdAt                    *time.Time
}

func decodeLegacyPayments(encoded string) ([]legacyPayment, error) {
	if strings.TrimSpace(encoded) == "null" {
		return nil, errors.New("payments JSON must not be null")
	}
	var entries []json.RawMessage
	if err := json.Unmarshal([]byte(encoded), &entries); err != nil || entries == nil {
		return nil, errors.New("payments JSON must be an array")
	}
	payments := make([]legacyPayment, 0, len(entries))
	seen := map[string]struct{}{}
	for i, entry := range entries {
		payment, err := decodeLegacyPayment(entry)
		if err != nil {
			return nil, fmt.Errorf("payment %d: %w", i+1, err)
		}
		if payment.id != "" {
			if _, exists := seen[payment.id]; exists {
				return nil, errors.New("duplicate payment id")
			}
			seen[payment.id] = struct{}{}
		}
		payments = append(payments, payment)
	}
	return payments, nil
}

// Each entry is already valid JSON from the outer array. Read scalar tokens
// directly: struct decoding folds key case and silently overwrites duplicates.
func decodeLegacyPayment(entry json.RawMessage) (legacyPayment, error) {
	decoder := json.NewDecoder(strings.NewReader(string(entry)))
	decoder.UseNumber()
	start, err := decoder.Token()
	if err != nil || start != json.Delim('{') {
		return legacyPayment{}, errors.New("malformed payment object")
	}
	p := legacyPayment{source: entry}
	var date string
	text := map[string]*string{
		"id": &p.id, "method": &p.method, "date": &date,
		"reference": &p.reference, "notes": &p.notes,
	}
	seen := make(map[string]bool)
	for decoder.More() {
		key, err := decoder.Token()
		name, ok := key.(string)
		if err != nil || !ok || seen[name] {
			return legacyPayment{}, errors.New("invalid or duplicate payment field")
		}
		seen[name] = true
		value, err := decoder.Token()
		if err != nil {
			return legacyPayment{}, err
		}
		switch name {
		case "amount":
			number, ok := value.(json.Number)
			if !ok {
				return legacyPayment{}, errors.New("payment amount must be a JSON number")
			}
			rat, ok := new(big.Rat).SetString(number.String())
			if !ok {
				return legacyPayment{}, errors.New("invalid payment amount")
			}
			rat.Mul(rat, big.NewRat(100, 1))
			if !rat.IsInt() || !rat.Num().IsInt64() {
				return legacyPayment{}, errors.New("payment amount must be exact cents")
			}
			p.amountCents = rat.Num().Int64()
		case "actor_id":
			if value == nil {
				continue
			}
			number, ok := value.(json.Number)
			if !ok {
				return legacyPayment{}, errors.New("payment actor_id must be an integer")
			}
			id, err := number.Int64()
			if err != nil {
				return legacyPayment{}, errors.New("invalid payment actor_id")
			}
			p.actorID = &id
		case "created_at":
			if value == nil {
				continue
			}
			stamp, ok := value.(string)
			if !ok {
				return legacyPayment{}, errors.New("payment created_at must be a string")
			}
			at, ok := parsePostgresInstant(stamp)
			if !ok {
				return legacyPayment{}, errors.New("invalid payment created_at")
			}
			p.createdAt = &at
		default:
			dest, known := text[name]
			s, ok := value.(string)
			if !known || !ok {
				return legacyPayment{}, errors.New("unknown payment field or invalid text value")
			}
			*dest = s
		}
	}
	if !seen["amount"] || p.method == "" {
		return legacyPayment{}, errors.New("malformed payment object")
	}
	received, ok := parsePostgresDate(date)
	if !ok {
		return legacyPayment{}, errors.New("invalid payment date")
	}
	p.date = received
	return p, nil
}

func contains(values []string, value string) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}
	return false
}

func (db *DB) ensureMigrationsTable(ctx context.Context) error {
	_, err := db.Pool.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		name TEXT PRIMARY KEY,
		applied_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`)
	return err
}

func RunMigrationsDir(ctx context.Context, dsn, dir string) error {
	db, err := Connect(ctx, dsn)
	if err != nil {
		return err
	}
	defer db.Close()

	migrationsFS := os.DirFS(dir)
	return db.Migrate(ctx, migrationsFS)
}

func RunMigrations(ctx context.Context, dsn string, migrationsFS fs.FS) error {
	db, err := Connect(ctx, dsn)
	if err != nil {
		return err
	}
	defer db.Close()

	return db.Migrate(ctx, migrationsFS)
}

func FindMigrations(dir string) ([]string, error) {
	var files []string
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.HasSuffix(d.Name(), ".up.sql") {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	return files, nil
}
