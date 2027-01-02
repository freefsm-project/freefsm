package handlers

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/freefsm-project/freefsm/internal/database"
	"github.com/freefsm-project/freefsm/internal/ent"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
)

// The archived testdata producer and the current instance fixture install
// their respective callbacks. Neither compiles against the other's APIs.
var pdfHistoricalProduce func(*testing.T, string)
var pdfHistoricalInstanceDSN func(*testing.T) string
var pdfHistoricalInstanceRouter func(*testing.T, *pgxpool.Pool, *ent.Client) http.Handler

// Build the complete expected rows before migration 128, independently of its
// default function. Keep this helper in the standalone historical harness.
func expectedAdmissionUpgrade(t *testing.T, pool *pgxpool.Pool, before map[string]string) map[string]string {
	t.Helper()
	var admissions string
	historyCheck(t, pool.QueryRow(context.Background(), `
		SELECT jsonb_agg(v ORDER BY v::text)::text
		FROM (
			SELECT a || jsonb_build_object('observed_epoch', s.epoch) AS v
			FROM jsonb_array_elements($1::jsonb) AS rows(a)
			CROSS JOIN session_instance s WHERE s.singleton
		) expected`, before["operation_admissions"]).Scan(&admissions))
	want := maps.Clone(before)
	want["operation_admissions"] = admissions
	return want
}

// This accepted source contains the old production PDF/Delivery producers, not
// merely an older subset of today's migration files.
const pdfHistoryProducer = "0ad7a81608426a76498d5f059df2fdb5401c52f9"

type pdfHistoricalExchange struct {
	Method, Path, Request, Response string
	Status                          int
}

type pdfHistoricalCapture struct {
	Schema, Token string
	Job           int64
	Documents     []string
	Reviews       []string
	Terminal      []pdfHistoricalExchange
	Rows          map[string]string
}

var pdfHistoricalTables = []string{"document_pdf_versions", "pdf_operations", "operation_admissions", "delivery_operations", "document_deliveries", "document_delivery_events", "authorization_audit", "authorization_grants", "issued_document_numbers", "customers", "jobs", "invoices", "estimates", "statuses", "invoice_payments", "payment_invoice_allocations", "customer_credits", "credit_applications", "settlement_idempotency", "settlement_reversals"}

func pdfHistoricalCall(t *testing.T, api http.Handler, token, method, path, body string, status int) pdfHistoricalExchange {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+token)
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	api.ServeHTTP(w, r)
	exchange := pdfHistoricalExchange{method, path, body, w.Body.String(), w.Code}
	if out := os.Getenv("FREEFSM_PDF_HISTORY_PRODUCE"); out != "" {
		file, err := os.OpenFile(filepath.Join(out, "exchanges.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		historyCheck(t, err)
		err = json.NewEncoder(file).Encode(exchange)
		historyCheck(t, file.Close())
		historyCheck(t, err)
	}
	if w.Code != status {
		t.Fatalf("%s %s: got %d want %d: %s", method, path, w.Code, status, w.Body.String())
	}
	return exchange
}

func pdfHistoricalData(t *testing.T, exchange pdfHistoricalExchange) map[string]any {
	t.Helper()
	var response struct{ Data map[string]any }
	historyCheck(t, json.Unmarshal([]byte(exchange.Response), &response))
	return response.Data
}

func pdfHistoricalCommand(t *testing.T, dir string, env []string, args ...string) []byte {
	t.Helper()
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Dir, cmd.Env = dir, append(os.Environ(), env...)
	output, err := cmd.CombinedOutput()
	// Retain failed child output too: a later assertion must not discard the
	// historical producer's only standalone execution evidence.
	log, logErr := os.CreateTemp(dir, "command-"+filepath.Base(args[0])+"-*.log")
	historyCheck(t, logErr)
	_, logErr = log.Write(output)
	historyCheck(t, log.Close())
	historyCheck(t, logErr)
	if cmd.ProcessState != nil {
		t.Logf("command=%q exit=%d log=%s", args, cmd.ProcessState.ExitCode(), log.Name())
	}
	if err != nil {
		t.Fatalf("%v: %v\n%s", args, err, output)
	}
	return output
}

// Both modes use this test entrypoint. The child is compiled inside an exact
// git archive with test-only files added; no production file is overlaid.
func TestPDFExactHistoricalProducerUpgradeReplayAPI(t *testing.T) {
	if os.Getenv("FREEFSM_TEST_DATABASE_URL") == "" {
		t.Skip("set FREEFSM_TEST_DATABASE_URL")
	}
	if out := os.Getenv("FREEFSM_PDF_HISTORY_PRODUCE"); out != "" {
		if pdfHistoricalProduce == nil {
			t.Fatal("historical production requires the archived producer")
		}
		pdfHistoricalProduce(t, out)
		return
	}
	ctx := context.Background()
	dir := t.TempDir()
	if evidence := os.Getenv("FREEFSM_PDF_HISTORY_EVIDENCE"); evidence != "" {
		historyCheck(t, os.MkdirAll(evidence, 0700))
		var err error
		dir, err = os.MkdirTemp(evidence, "producer-")
		historyCheck(t, err)
		t.Logf("historical capture directory=%s", dir)
	}
	archive := filepath.Join(dir, "source.tar")
	cmd := exec.Command("git", "archive", "--format=tar", "--output="+archive, pdfHistoryProducer)
	cmd.Dir = "../.."
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("archive: %v %s", err, output)
	}
	source := filepath.Join(dir, "producer")
	historyCheck(t, os.Mkdir(source, 0700))
	pdfHistoricalCommand(t, dir, nil, "tar", "-xf", archive, "-C", source)
	harness, err := os.ReadFile("pdf_exact_history_test.go")
	historyCheck(t, err)
	historyCheck(t, os.WriteFile(filepath.Join(source, "internal/handlers/pdf_exact_history_test.go"), harness, 0600))
	producer, err := os.ReadFile("testdata/pdf-history/producer.go")
	historyCheck(t, err)
	historyCheck(t, os.WriteFile(filepath.Join(source, "internal/handlers/pdf_history_producer_test.go"), producer, 0600))
	archiveBytes, err := os.ReadFile(archive)
	historyCheck(t, err)
	historyEqual(t, "exact historical source archive", fmt.Sprintf("%x", sha256.Sum256(archiveBytes)), "e97332582f2959d49c372f461b38e0753ae703646fb4919a030d28d04560e278")
	t.Logf("historical production commit=%s archive_sha256=%x harness_sha256=%x producer_sha256=%x", pdfHistoryProducer, sha256.Sum256(archiveBytes), sha256.Sum256(harness), sha256.Sum256(producer))
	output = pdfHistoricalCommand(t, source, []string{"FREEFSM_PDF_HISTORY_PRODUCE=" + dir}, "go", "test", "-race", "-json", "-count=1", "-timeout=10m", "./internal/handlers", "-run", "^TestPDFExactHistoricalProducerUpgradeReplayAPI$")
	historyCheck(t, os.WriteFile(filepath.Join(dir, "producer.jsonl"), output, 0600))
	t.Logf("historical producer raw events:\n%s", output)
	raw, err := os.ReadFile(filepath.Join(dir, "capture.json"))
	historyCheck(t, err)
	var capture pdfHistoricalCapture
	historyCheck(t, json.Unmarshal(raw, &capture))
	if pdfHistoricalInstanceDSN == nil || pdfHistoricalInstanceRouter == nil {
		t.Fatal("current historical replay requires its instance fixture")
	}
	dsn := pdfHistoricalInstanceDSN(t)
	root, err := pgxpool.New(ctx, dsn)
	historyCheck(t, err)
	t.Cleanup(func() {
		_, err := root.Exec(ctx, "DROP SCHEMA IF EXISTS "+pgx.Identifier{capture.Schema}.Sanitize()+" CASCADE")
		historyCheck(t, err)
		root.Close()
	})
	pdfHistoricalCommand(t, dir, nil, "psql", dsn, "-Xq", "-v", "ON_ERROR_STOP=1", "-f", filepath.Join(dir, "history.sql"))
	// The dump's isolated historical schema becomes the sole instance schema;
	// rows and immutable producer facts are not rewritten.
	_, err = root.Exec(ctx, "DROP SCHEMA public; ALTER SCHEMA "+pgx.Identifier{capture.Schema}.Sanitize()+" RENAME TO public")
	historyCheck(t, err)
	pool, err := pgxpool.New(ctx, dsn)
	historyCheck(t, err)
	t.Cleanup(pool.Close)
	config, err := pgx.ParseConfig(dsn)
	historyCheck(t, err)
	client := ent.NewClient(ent.Driver(entsql.OpenDB(dialect.Postgres, stdlib.OpenDB(*config))))
	t.Cleanup(func() { historyCheck(t, client.Close()) })
	historyEqual(t, "restored producer facts", historyDurableRows(t, pool, pdfHistoricalTables), capture.Rows)
	expected := expectedAdmissionUpgrade(t, pool, capture.Rows)
	for range 2 {
		historyCheck(t, (&database.DB{Pool: pool}).Migrate(ctx, database.MigrationFS()))
		historyEqual(t, "upgrade preserves exact historical facts", historyDurableRows(t, pool, pdfHistoricalTables), expected)
	}
	api := pdfHistoricalInstanceRouter(t, pool, client)
	for _, original := range capture.Terminal {
		replay := pdfHistoricalCall(t, api, capture.Token, original.Method, original.Path, original.Request, original.Status)
		// Error envelopes have a fresh HTTP request ID; the receipt fetched below
		// is the immutable operation result, not that transport correlation ID.
		var before, after map[string]any
		historyCheck(t, json.Unmarshal([]byte(original.Response), &before))
		historyCheck(t, json.Unmarshal([]byte(replay.Response), &after))
		for _, value := range []map[string]any{before, after} {
			if failure, ok := value["error"].(map[string]any); ok {
				delete(failure, "request_id")
			}
		}
		historyEqual(t, "original terminal response", after, before)
	}
	historyEqual(t, "terminal replay creates no effects", historyDurableRows(t, pool, pdfHistoricalTables), expected)
	for index, path := range capture.Documents {
		versions := pdfHistoricalData(t, pdfHistoricalCall(t, api, capture.Token, "GET", path+"/pdf/versions", "", 200))["versions"].([]any)
		if len(versions) != 1 || versions[0].(map[string]any)["stale"] != false {
			t.Fatalf("known historical source must remain current: %v", versions)
		}
		key := newOperationKey()
		intent := func(id, review string) string {
			return fmt.Sprintf(`{"operation_id":%q,"job_id":%d,"source_token":%q,"depends_on":[]}`, id, capture.Job, review)
		}
		old := pdfHistoricalCall(t, api, capture.Token, "POST", path+"/pdf/generate", intent(key, capture.Reviews[index]), 409)
		assertContains(t, old.Response, "source_drift")
		current := pdfHistoricalData(t, pdfHistoricalCall(t, api, capture.Token, "GET", path+"/pdf/source", "", 200))["source_token"].(string)
		if current == capture.Reviews[index] {
			t.Fatal("old unaccepted review survived source identity upgrade")
		}
		pdfHistoricalCall(t, api, capture.Token, "POST", path+"/pdf/generate", intent(key, current), 409)
		repaired := pdfHistoricalData(t, pdfHistoricalCall(t, api, capture.Token, "POST", path+"/pdf/generate", intent(newOperationKey(), current), 200))
		historyEqual(t, "explicit repair accepted", repaired["outcome"], "accepted")
	}
	// Repairs append new facts; every original row, including immutable bytes,
	// intent bindings, audit and grants, must still exist exactly as captured.
	appended := map[string]int{"document_pdf_versions": 2, "pdf_operations": 4, "operation_admissions": 4, "authorization_audit": 2}
	current := historyDurableRows(t, pool, pdfHistoricalTables)
	for table, original := range expected {
		if extra := appended[table]; extra != 0 {
			var preserved bool
			historyCheck(t, pool.QueryRow(ctx, `SELECT $1::jsonb @> $2::jsonb AND jsonb_array_length($1::jsonb)=jsonb_array_length($2::jsonb)+$3`, current[table], original, extra).Scan(&preserved))
			if !preserved {
				t.Fatalf("repair changed historical %s or appended unexpected facts", table)
			}
		} else {
			historyEqual(t, "repair preserves "+table, current[table], original)
		}
	}
}
