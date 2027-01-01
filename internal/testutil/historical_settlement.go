package testutil

import (
	"context"
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"testing/fstest"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// HistoricalSettlementSource is a pinned, pre-090 tree whose 042 predates
// settlement_legacy_evidence. Only use it to build an empty source fixture.
// Today's runner reconciles a different 042 output even with zero invoices.
type HistoricalSettlementSource struct{ fstest.MapFS }

func (source HistoricalSettlementSource) Install(ctx context.Context, pool *pgxpool.Pool, migrate func(context.Context, fs.FS) error) error {
	const settlement = "042_normalized_invoice_settlement.up.sql"
	const conversion = "043_estimate_invoice_conversion.up.sql"
	const workflow = "044_category_status_workflows.up.sql"
	if source.MapFS[conversion] == nil {
		return fmt.Errorf("missing historical %s", conversion)
	}
	var empty bool
	if err := pool.QueryRow(ctx, `SELECT NOT EXISTS (SELECT FROM pg_class
		WHERE relnamespace=current_schema()::regnamespace AND relkind IN ('r','p','v','m','f','S')
		AND relname <> 'schema_migrations')`).Scan(&empty); err != nil {
		return err
	}
	if !empty {
		return fmt.Errorf("historical initializer requires an empty fixture schema")
	}
	// The database fixture already creates the ledger; the HTTP fixture does not.
	if err := migrate(ctx, fstest.MapFS{}); err != nil {
		return err
	}
	if err := pool.QueryRow(ctx, `SELECT NOT EXISTS (SELECT FROM schema_migrations)`).Scan(&empty); err != nil {
		return err
	}
	if !empty {
		return fmt.Errorf("historical initializer requires an empty ledger")
	}
	before := fstest.MapFS{}
	for name, file := range source.MapFS {
		if name < settlement {
			before[name] = file
		}
	}
	if err := migrate(ctx, before); err != nil {
		return err
	}
	// Preserve the pinned SQL and checkpoint each migration in its own
	// transaction. Splitting the tree at 042 also means the current runner
	// cannot certify fresh workflow seeds at 044.
	apply := func(file, setup string) error {
		sql, err := fs.ReadFile(source, file)
		if err != nil {
			return err
		}
		return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			const ledger = `SELECT ARRAY(SELECT to_jsonb(m)::text FROM schema_migrations m)`
			var before, after []string
			if err := tx.QueryRow(ctx, ledger).Scan(&before); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, setup); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, string(sql)); err != nil {
				return err
			}
			name := strings.TrimSuffix(file, ".up.sql")
			var recorded, checkpoint string
			if err := tx.QueryRow(ctx, `INSERT INTO schema_migrations AS m(name) VALUES ($1)
				RETURNING name,to_jsonb(m)::text`, name).Scan(&recorded, &checkpoint); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `SET CONSTRAINTS ALL IMMEDIATE`); err != nil {
				return err
			}
			if err := tx.QueryRow(ctx, ledger).Scan(&after); err != nil {
				return err
			}
			expected := append(before, checkpoint)
			slices.Sort(expected)
			slices.Sort(after)
			if recorded != name || !slices.Equal(expected, after) {
				return fmt.Errorf("unexpected historical checkpoint for %s", name)
			}
			return nil
		})
	}
	if err := apply(settlement, historicalEmptySettlement); err != nil {
		return fmt.Errorf("historical 042: %w", err)
	}
	if err := migrate(ctx, fstest.MapFS{conversion: source.MapFS[conversion]}); err != nil {
		return err
	}
	if err := apply(workflow, historicalFreshWorkflow); err != nil {
		return fmt.Errorf("historical 044: %w", err)
	}
	if err := migrate(ctx, source); err != nil {
		return err
	}
	var historical bool
	if err := pool.QueryRow(ctx, `SELECT to_regclass('settlement_legacy_evidence') IS NULL
		AND NOT EXISTS (SELECT FROM pg_attribute WHERE attrelid='invoice_payments'::regclass
			AND attname='legacy_receipt_id' AND NOT attisdropped)`).Scan(&historical); err != nil {
		return err
	}
	if !historical {
		return fmt.Errorf("expected historical settlement schema before migration 090")
	}
	return nil
}

// Empty-install branch of the pinned database.go tenancy and settlement
// preflights. No historical payment conversion is simulated here.
const historicalEmptySettlement = `
DO $$
DECLARE tenant bigint; tbl text;
BEGIN
  LOCK TABLE companies, invoices IN ACCESS EXCLUSIVE MODE;
  IF EXISTS (SELECT FROM companies) OR EXISTS (SELECT FROM invoices) THEN
    RAISE EXCEPTION 'historical fixture requires empty companies and invoices';
  END IF;
  INSERT INTO companies(name,slug)
    SELECT coalesce(CASE WHEN count(*)=1 THEN max(nullif(trim(business_name),'')) END,'FreeFSM'),'legacy'
    FROM company_settings RETURNING id INTO tenant;
  FOR tbl IN SELECT table_name FROM information_schema.columns
    JOIN information_schema.tables USING (table_catalog,table_schema,table_name)
    WHERE table_schema=current_schema() AND table_type='BASE TABLE' AND column_name='company_id' ORDER BY table_name
  LOOP
    EXECUTE format('UPDATE %I SET company_id=$1 WHERE company_id IS NULL',tbl) USING tenant;
  END LOOP;
END $$;
CREATE TABLE settlement_migration_invoice_totals (
  invoice_id bigint PRIMARY KEY REFERENCES invoices(id) ON DELETE CASCADE,
  total_cents bigint NOT NULL CHECK(total_cents >= 0));
CREATE TABLE settlement_migration_payments (
  invoice_id bigint NOT NULL REFERENCES invoices(id) ON DELETE CASCADE, ordinal integer NOT NULL,
  amount_cents bigint NOT NULL CHECK(amount_cents > 0), method text NOT NULL, received_date date NOT NULL,
  reference text NOT NULL, notes text NOT NULL, PRIMARY KEY(invoice_id,ordinal));`

// Fresh seed mapping from 24146beb and 79b92c67 workflow_preflight.go.
// v0.7.0 instead performs its own mapping directly in 044.
const historicalFreshWorkflow = `
LOCK TABLE statuses,status_workflows,jobs,projects,estimates,invoices IN ACCESS EXCLUSIVE MODE;
SELECT set_config('freefsm.workflow_review',coalesce((SELECT jsonb_object_agg(s.id::text,w.object_type||':'||
  CASE lower(s.name) WHEN 'scheduled' THEN 'pending' WHEN 'on hold' THEN 'pending'
    WHEN 'opportunity' THEN 'new' WHEN 'planning' THEN 'in_progress' WHEN 'declined' THEN 'rejected'
    WHEN 'paid' THEN 'sent' WHEN 'partially paid' THEN 'sent' ELSE replace(lower(s.name),' ','_') END)::text
  FROM statuses s JOIN status_workflows w ON w.id=s.workflow_id),'{}'),true)`
