package main

import (
	"archive/zip"
	"bytes"
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/freefsm-project/freefsm/internal/database"
	"github.com/jackc/pgx/v5"
)

func TestHistoricalPaymentAndDeliveryMigrationModes(t *testing.T) {
	binary, _, source := installationFixture(t)
	populateHistoricalPayment(t, source)
	// Require the actual joined history before accepting it as a baseline.
	const populated = `SELECT (count(*)=1 AND
		(SELECT count(*) FROM activity_logs WHERE action IN ('payment_recorded','document_delivery_queued'))=2)::text
		FROM invoices i JOIN invoice_payments p ON p.invoice_id=i.id
		JOIN payment_invoice_allocations a ON a.payment_id=p.id AND a.invoice_id=i.id
		JOIN settlement_idempotency k ON k.result_id=p.id AND k.operation='record_payment'
		JOIN document_deliveries d ON d.invoice_id=i.id AND d.actor_id=p.actor_id
		JOIN document_delivery_events e ON e.delivery_id=d.id AND e.actor_id=d.actor_id
		WHERE pg_typeof(i.tax_rate)='numeric'::regtype AND i.tax_rate::text='0.00'
		AND i.settlement_state='partially_paid' AND p.amount_cents=2500 AND a.amount_cents=2500
		AND d.state='queued' AND d.lifetime_attempt_count=0 AND e.to_state='queued'`
	if migrationSnapshot(t, source, populated) != "true" {
		t.Fatal("incomplete historical Payment or queued Delivery")
	}
	checkFacts := historicalPaymentFacts(t, source)
	original := migrationSnapshot(t, source, migrationLedger)
	archive := filepath.Join(t.TempDir(), "source.dump")
	if out, err := exec.Command("pg_dump", "--format=custom", "--file", archive, "--dbname", source.Config().ConnString()).CombinedOutput(); err != nil {
		t.Fatalf("dump v0.7.0: %v: %s", err, out)
	}
	expected, err := fs.Glob(database.MigrationFS(), "*.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	for i, path := range expected {
		expected[i] = strings.TrimSuffix(path, ".up.sql")
	}
	t.Setenv("FREEFSM_INSTALLATION_BINARY", binary)
	for _, mode := range []string{"explicit", "startup"} {
		t.Run(mode, func(t *testing.T) {
			_, env, db := installationFixture(t)
			if out, err := exec.Command("pg_restore", "--exit-on-error", "--no-owner", "--no-privileges", "--dbname", db.Config().ConnString(), archive).CombinedOutput(); err != nil {
				t.Fatalf("restore v0.7.0: %v: %s", err, out)
			}
			checkFacts(t, db)
			if migrationSnapshot(t, db, populated) != "true" || migrationSnapshot(t, db, migrationLedger) != original {
				t.Fatal("clone changed v0.7.0 facts or source ledger")
			}
			var completed string
			for pass := 1; pass <= 2; pass++ {
				if mode == "startup" {
					// Stop the server before comparison and before the next start.
					if !t.Run("serve", func(t *testing.T) { startInstallationHTTP(t, binary, env) }) {
						return
					}
				} else if out, err := runInstallationCLI(binary, env, "", "-migrate"); err != nil || !bytes.Contains(out, []byte("database migrations applied")) {
					t.Fatalf("migration pass %d: %v: %s", pass, err, out)
				}
				checkFacts(t, db)
				// 085_commercial_financial preserves the recorded decimal spelling
				// as text and leaves legacy calculations unversioned.
				if migrationSnapshot(t, db, `SELECT (pg_typeof(tax_rate)='text'::regtype AND financial='')::text FROM invoices`) != "true" {
					t.Fatalf("pass %d lost the legacy Invoice financial interpretation", pass)
				}
				// A v0.7.0 Delivery has no recorded sender. It must remain
				// ineligible for dispatch, including during ordinary startup.
				const retained = `SELECT (
					(SELECT sender_address IS NULL AND dispatch_boundary_known IS NULL FROM document_deliveries)
					AND (SELECT attempt_token IS NULL AND message_id IS NULL FROM document_delivery_events)
					AND EXISTS (SELECT FROM settlement_idempotency k
						JOIN invoice_payments p ON p.id=k.result_id
						JOIN operation_admissions a ON a.operation_id=k.idempotency_key::uuid
						WHERE a.operation_type='settlement.legacy' AND a.client_key='legacy.unknown' AND a.user_id=p.actor_id)
					AND NOT EXISTS (SELECT FROM settlement_reversals)
					AND NOT EXISTS (SELECT FROM customer_credits))::text`
				if migrationSnapshot(t, db, retained) != "true" {
					t.Fatalf("pass %d changed legacy payment binding, settlement or unknown Delivery evidence", pass)
				}
				var names []string
				var inherited bool
				if err := db.QueryRow(context.Background(), `SELECT array_agg(name ORDER BY name COLLATE "C"),
					jsonb_agg(m) @> $1::jsonb FROM schema_migrations m`, original).Scan(&names, &inherited); err != nil {
					t.Fatal(err)
				}
				if !inherited || !slices.Equal(names, expected) {
					t.Fatalf("pass %d changed inherited ledger rows or missed candidate migrations", pass)
				}
				current := migrationSnapshot(t, db, migrationLedger)
				if pass == 2 && completed != current {
					t.Fatal("rerun changed completed ledger")
				}
				completed = current
			}
		})
	}
}

// Compare every source column, including the exact PDF, receipt, timestamps
// and event metadata. New columns are checked separately where relevant.
func historicalPaymentFacts(t *testing.T, source *pgx.Conn) func(*testing.T, *pgx.Conn) {
	t.Helper()
	queries := map[string]string{
		"invoice": `SELECT jsonb_agg(jsonb_build_array(id,company_id,customer_id,invoice_number,status_id,
			line_items,tax_rate::text,settlement_state,deleted_at,conversion_hidden_at) ORDER BY id)::text FROM invoices`,
		"settings": `SELECT jsonb_agg(jsonb_build_array(company_id,timezone,next_invoice_number) ORDER BY id)::text FROM company_settings`,
	}
	return historicalFacts(t, source, queries, "invoice_payments", "payment_invoice_allocations", "settlement_idempotency",
		"document_deliveries", "document_delivery_events", "activity_logs")
}

func historicalFacts(t *testing.T, source *pgx.Conn, queries map[string]string, tables ...string) func(*testing.T, *pgx.Conn) {
	t.Helper()
	for _, table := range tables {
		var columns string
		if err := source.QueryRow(context.Background(), `SELECT string_agg(quote_ident(column_name),',' ORDER BY ordinal_position)
			FROM information_schema.columns WHERE table_schema=current_schema() AND table_name=$1`, table).Scan(&columns); err != nil {
			t.Fatal(err)
		}
		queries[table] = `SELECT jsonb_agg(to_jsonb(r) ORDER BY to_jsonb(r))::text FROM (SELECT ` + columns + ` FROM ` + table + `) r`
	}
	want := make(map[string]string)
	for name, query := range queries {
		want[name] = migrationSnapshot(t, source, query)
	}
	return func(t *testing.T, db *pgx.Conn) {
		t.Helper()
		for name, query := range queries {
			if migrationSnapshot(t, db, query) != want[name] {
				t.Fatalf("changed historical %s", name)
			}
		}
	}
}

// Compile the fixture inside the pinned module so that initialization, SQL,
// settlement and outbox behavior all come from the same historical product.
func populateHistoricalPayment(t *testing.T, source *pgx.Conn) {
	t.Helper()
	runHistoricalDriver(t, source, historicalV070, "testdata/v070_payment.go")
}

const historicalV070 = "4d0a97ee316753214410502e98f88613edbf7adc"

func runHistoricalDriver(t *testing.T, source *pgx.Conn, commit, driverPath string) {
	t.Helper()
	dir := t.TempDir()
	cmd := exec.Command("git", "archive", "--format=zip", commit, "go.mod", "go.sum", "internal")
	cmd.Dir = "../.."
	data, err := cmd.Output()
	if err != nil {
		t.Fatalf("archive %s: %v", commit, err)
	}
	tree, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.CopyFS(dir, tree); err != nil {
		t.Fatal(err)
	}
	driver, err := os.ReadFile(driverPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "fixture.go"), driver, 0600); err != nil {
		t.Fatal(err)
	}
	cmd = exec.Command("go", "run", "-mod=readonly", "fixture.go")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOPROXY=off", "FREEFSM_FIXTURE_DSN="+source.Config().ConnString())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%s source: %v: %s", commit, err, out)
	}
}
