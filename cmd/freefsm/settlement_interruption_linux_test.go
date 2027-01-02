package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/freefsm-project/freefsm/internal/database"
	"github.com/freefsm-project/freefsm/internal/instancecontrol"
	"github.com/jackc/pgx/v5"
	"golang.org/x/sys/unix"
)

func TestStartupInterruptedSettlementCutover(t *testing.T) {
	binary, env, db := installationFixture(t)
	installMigrationSource(t, db, "042_")
	state := t.TempDir()
	env = append(env, "FREEFSM_STATE_DIR="+state)
	control, err := instancecontrol.New(state)
	if err != nil {
		t.Fatal(err)
	}
	const receipt = `[{"id":"50000000-0000-4000-8000-000000000017","amount":125,"method":"check","date":"2020-01-02","reference":"A"}]`
	if _, err := db.Exec(t.Context(), `INSERT INTO companies(id,name,slug) VALUES(10910,'Legacy company','legacy-company');
		UPDATE company_settings SET company_id=10910,business_name='Legacy company',timezone='UTC',next_invoice_number=102;
		INSERT INTO customers(id,company_id,display_name) VALUES(10911,10910,'Legacy customer');
		INSERT INTO estimates(id,company_id,customer_id,title,status_id) VALUES(10912,10910,10911,'Original estimate',13);
		INSERT INTO invoices(id,company_id,customer_id,estimate_id,invoice_number,title,status_id,line_items,payments)
		VALUES(10913,10910,10911,10912,101,'Original invoice',9,'[{"title":"Work","quantity":1,"unit_price":100}]','`+receipt+`');
		SELECT setval('shared_doc_seq',10913)`); err != nil {
		t.Fatal(err)
	}
	seedReviewedAccounts(t, db)
	// The Partially Paid label is deliberately inconsistent with the receipt.
	// Review the actual inventory again after 043 adds conversion capabilities.
	review := func() ([]string, []byte) {
		t.Helper()
		var inventory database.WorkflowPreflight
		if err := json.Unmarshal(exportWorkflowInventory(t, binary, env), &inventory); err != nil {
			t.Fatal(err)
		}
		inventory.Mappings = syntheticWorkflowMappings()
		inventory.Mappings["8"], inventory.Mappings["9"] = "invoice:sent", "invoice:sent"
		data, err := json.Marshal(inventory)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(t.TempDir(), "review.json")
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		return append(env, "FREEFSM_WORKFLOW_MAPPING_FILE="+path), data
	}
	checkLinks := historicalFacts(t, db, map[string]string{
		"document links": `SELECT jsonb_build_array(i.id,i.company_id,i.customer_id,i.invoice_number,i.title,i.line_items,
			i.estimate_id,e.title,e.status_id,c.next_invoice_number)::text
			FROM invoices i JOIN estimates e ON (e.id,e.company_id,e.customer_id)=(i.estimate_id,i.company_id,i.customer_id)
			JOIN company_settings c ON c.company_id=i.company_id WHERE i.id=10913`,
	})
	files, err := fs.Glob(database.MigrationFS(), "*.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	for i, file := range files {
		files[i] = strings.TrimSuffix(file, ".up.sql")
	}
	checkLedger := func(inherited string, expected []string) string {
		t.Helper()
		var names []string
		var preserved bool
		if err := db.QueryRow(t.Context(), `SELECT array_agg(name ORDER BY name COLLATE "C"),jsonb_agg(m) @> $1::jsonb
			FROM schema_migrations m`, inherited).Scan(&names, &preserved); err != nil || !preserved || !slices.Equal(names, expected) {
			t.Fatalf("migration ledger mismatch: inherited=%v entries=%d want=%d err=%v", preserved, len(names), len(expected), err)
		}
		return migrationSnapshot(t, db, migrationLedger)
	}
	checkClosed := func() {
		t.Helper()
		// All four claim stores first appear after 044. Probe the shared
		// admission gate too, both during migration and after the owner dies.
		if _, release, err := control.Enter(t.Context()); !errors.Is(err, instancecontrol.ErrMaintenance) {
			if release != nil {
				release()
			}
			t.Fatalf("expected maintenance denial: %v", err)
		}
		if !admissionClosed(state) || migrationSnapshot(t, db, `SELECT (to_regclass('document_deliveries') IS NULL
			AND to_regclass('export_jobs') IS NULL AND to_regclass('password_recovery_requests') IS NULL
			AND to_regclass('lease_billing_worker_state') IS NULL)::text`) != "true" {
			t.Fatal("admission reopened or worker claim stores installed during cutover")
		}
	}
	source := migrationSnapshot(t, db, migrationLedger)
	initial, _ := review()
	interruptWorkflowCheckpoint(t, binary, initial, db, checkClosed)
	checkClosed()
	before044, found := slices.BinarySearch(files, "044_category_status_workflows")
	if !found {
		t.Fatal("missing workflow migration")
	}
	checkpoint := checkLedger(source, files[:before044])
	if migrationSnapshot(t, db, `SELECT (i.status_id=9 AND s.document_role='standard'
		AND NOT EXISTS(SELECT FROM pg_attribute WHERE attrelid='statuses'::regclass AND attname='category_key' AND NOT attisdropped)
		AND to_regclass('workflow_migration_evidence') IS NULL)::text
		FROM invoices i JOIN statuses s ON s.id=i.status_id WHERE i.id=10913`) != "true" {
		t.Fatal("044 did not roll back to the original workflow reference")
	}
	checkMoney := func() {
		t.Helper()
		checkLinks(t, db)
		var correct bool
		if err := db.QueryRow(t.Context(), `SELECT count(*)=1 AND (SELECT count(*) FROM invoice_payments)=1
			AND (SELECT count(*) FROM invoices)=1 AND (SELECT count(*) FROM customer_credits)=1
			AND NOT EXISTS(SELECT FROM pg_attribute WHERE attrelid='invoices'::regclass AND attname='payments' AND NOT attisdropped)
			AND to_regclass('settlement_migration_payments') IS NULL AND to_regclass('settlement_migration_invoice_totals') IS NULL
			AND NOT EXISTS(SELECT FROM settlement_idempotency) AND NOT EXISTS(SELECT FROM settlement_reversals)
			AND NOT EXISTS(SELECT FROM credit_applications) AND NOT EXISTS(SELECT FROM credit_refunds)
			AND NOT EXISTS(SELECT FROM estimate_invoice_conversion_cycles)
			AND NOT EXISTS(SELECT FROM estimate_invoice_conversion_operations)
			FROM invoices i JOIN invoice_payments p ON (p.invoice_id,p.customer_id,p.company_id)=(i.id,i.customer_id,i.company_id)
			JOIN settlement_legacy_evidence e ON e.payment_id=p.id
			JOIN payment_invoice_allocations a ON a.payment_id=p.id AND a.invoice_id=i.id
			JOIN customer_credits c ON c.source_payment_id=p.id AND (c.customer_id,c.company_id)=(i.customer_id,i.company_id)
			WHERE i.id=10913 AND i.settlement_state='paid' AND p.amount_cents=12500 AND a.amount_cents=10000
			AND c.original_amount_cents=2500 AND p.method='check' AND p.reference='A' AND p.received_date='2020-01-02'
			AND p.actor_id IS NULL AND p.created_at IS NULL AND e.source=$1::jsonb->0
			AND p.id::text=e.source->>'id' AND p.legacy_receipt_id=p.id::text
			AND e.review_issues='["actor_unknown","entry_time_unknown"]'`, receipt).Scan(&correct); err != nil || !correct {
			t.Fatalf("normalized settlement, provenance or conversion history mismatch: %v", err)
		}
	}
	checkMoney()
	checkOriginals := historicalFacts(t, db, map[string]string{}, "invoice_payments", "settlement_legacy_evidence",
		"payment_invoice_allocations", "customer_credits")
	resume, reviewed := review()
	checkClosed()
	if out, err := runInstallationCLI(binary, resume, "", "-migrate"); err != nil || !bytes.Contains(out, []byte("database migrations applied")) {
		t.Fatalf("resume reviewed migration: %v: %s", err, out)
	}
	var completed string
	for pass := range 2 {
		if pass == 1 && !t.Run("restart", func(t *testing.T) { startInstallationHTTP(t, binary, env) }) {
			return
		}
		checkMoney()
		checkOriginals(t, db)
		current := checkLedger(checkpoint, files)
		if pass == 1 && current != completed {
			t.Fatal("restart rewrote completed migration history")
		}
		completed = current
		var canonical bool
		if err := db.QueryRow(t.Context(), `SELECT count(*)=1 FROM invoices i JOIN statuses s ON s.id=i.status_id
			CROSS JOIN workflow_migration_evidence w WHERE i.id=10913 AND s.id=7 AND s.category_key='invoice:sent'
			AND w.snapshot=$1::jsonb->>'snapshot' AND w.mappings=$1::jsonb->'mappings' AND w.evidence=$1::jsonb->'evidence'`,
			reviewed).Scan(&canonical); err != nil || !canonical {
			t.Fatalf("missing reviewed manual workflow or evidence: %v", err)
		}
	}
}

func interruptWorkflowCheckpoint(t *testing.T, binary string, env []string, db *pgx.Conn, checkClosed func()) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	// As in TestSignalDuringInstalledMigration, pause after the SQL and
	// before the checkpoint. The parent owns the blocking database session.
	if _, err := db.Exec(ctx, `CREATE FUNCTION hold_workflow_checkpoint() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN PERFORM pg_advisory_xact_lock(1110044); RETURN NEW; END $$;
		CREATE TRIGGER hold_checkpoint BEFORE INSERT ON schema_migrations FOR EACH ROW
		WHEN (NEW.name='044_category_status_workflows') EXECUTE FUNCTION hold_workflow_checkpoint();
		SELECT pg_advisory_lock(1110044)`); err != nil {
		t.Fatal(err)
	}
	reservation, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := reservation.Addr().String()
	reservation.Close()
	cmd := exec.Command(binary)
	cmd.Dir, cmd.Env = filepath.Dir(binary), append(env, "FREEFSM_ADDR="+addr)
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	pidfd := -1
	cmd.SysProcAttr = &syscall.SysProcAttr{PidFD: &pidfd}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer unix.Close(pidfd)
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	waited := false
	defer func() {
		if !waited {
			_ = unix.PidfdSendSignal(pidfd, unix.SIGKILL, nil, 0)
			<-done
		}
	}()
	for {
		var blocked bool
		if err := db.QueryRow(ctx, `SELECT EXISTS(SELECT FROM pg_stat_activity WHERE datname=current_database()
			AND wait_event_type='Lock' AND query LIKE 'INSERT INTO schema_migrations%'
			AND pg_backend_pid()=ANY(pg_blocking_pids(pid)))`).Scan(&blocked); err != nil {
			t.Fatalf("waiting for workflow checkpoint: %v", err)
		}
		if blocked {
			break
		}
		select {
		case err := <-done:
			waited = true
			t.Fatalf("startup exited before 044 checkpoint: %v: %s", err, output.Bytes())
		case <-time.After(20 * time.Millisecond):
		}
	}
	checkClosed()
	if conn, err := net.DialTimeout("tcp", addr, time.Second); err == nil {
		conn.Close()
		t.Fatal("listener admitted a connection during workflow cutover")
	} else if !errors.Is(err, syscall.ECONNREFUSED) {
		t.Fatalf("cannot establish listener refusal: %v", err)
	}
	if err := unix.PidfdSendSignal(pidfd, unix.SIGKILL, nil, 0); err != nil {
		t.Fatal(err)
	}
	err = <-done
	waited = true
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL ||
		bytes.Contains(output.Bytes(), []byte("msg=listening")) {
		t.Fatalf("unexpected startup outcome at 044: %v", err)
	}
	// DROP waits for PostgreSQL to finish the disconnected transaction.
	if _, err := db.Exec(ctx, `SELECT pg_advisory_unlock(1110044);
		DROP TRIGGER hold_checkpoint ON schema_migrations; DROP FUNCTION hold_workflow_checkpoint()`); err != nil {
		t.Fatal(err)
	}
}
