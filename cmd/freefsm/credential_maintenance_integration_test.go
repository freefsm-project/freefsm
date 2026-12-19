package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/freefsm-project/freefsm/internal/credentials"
	"github.com/freefsm-project/freefsm/internal/database"
	"github.com/freefsm-project/freefsm/internal/instancecontrol"
)

func TestWorkflowPreflightPreservesCredentialRemediation(t *testing.T) {
	binary, env, db := installationFixture(t)
	ctx := context.Background()
	legacy := fstest.MapFS{}
	entries, err := fs.ReadDir(database.MigrationFS(), ".")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Name() >= "044_" || !strings.HasSuffix(entry.Name(), ".up.sql") {
			continue
		}
		data, err := fs.ReadFile(database.MigrationFS(), entry.Name())
		if err != nil {
			t.Fatal(err)
		}
		legacy[entry.Name()] = &fstest.MapFile{Data: data}
	}
	if err := database.RunMigrations(ctx, db.Config().ConnString(), legacy); err != nil {
		t.Fatal(err)
	}
	const password = "workflow-legacy-canary"
	if _, err := db.Exec(ctx, `UPDATE company_settings SET smtp_password=$1`, password); err != nil {
		t.Fatal(err)
	}
	state := t.TempDir()
	key := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32))
	env = append(env, "FREEFSM_STATE_DIR="+state, "FREEFSM_CREDENTIAL_KEYS="+key)
	report := filepath.Join(t.TempDir(), "workflow.json")
	if _, err := runInstallationCLI(binary, env, "", "-workflow-preflight", report); err != nil {
		t.Fatalf("legacy workflow review: %v", err)
	}
	data, err := os.ReadFile(report)
	var inventory database.WorkflowPreflight
	if err != nil || json.Unmarshal(data, &inventory) != nil || inventory.Snapshot == "" || bytes.Contains(data, []byte(password)) {
		t.Fatal("missing or unsafe workflow evidence")
	}
	if _, err := runInstallationCLI(binary, env, "", "-workflow-preflight", report); err == nil {
		t.Fatal("workflow review overwrote existing evidence")
	}
	if _, err := os.Lstat(filepath.Join(state, "maintenance")); !os.IsNotExist(err) {
		t.Error("workflow review published a maintenance decision before credential remediation")
	}
	var rows []database.CredentialStatus
	cmd := exec.Command(binary, "-credentials", "inventory")
	cmd.Dir, cmd.Env = filepath.Dir(binary), env
	out, err := cmd.Output()
	if err != nil || json.Unmarshal(out, &rows) != nil || len(rows) != 1 || rows[0].State != "requires-provenance" {
		t.Fatal("workflow review blocked legacy credential inventory")
	}
	review, err := json.Marshal([]database.LegacyCredentialReview{{ID: rows[0].ID, Revision: rows[0].Revision, Source: "pre-v1-smtp-plaintext", ExpectedPassword: password}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := runInstallationCLI(binary, env, string(review), "-credentials", "migrate"); err != nil {
		t.Fatal("workflow review blocked legacy credential migration")
	}
	var unchanged bool
	if err := db.QueryRow(ctx, `SELECT NOT EXISTS (SELECT FROM schema_migrations WHERE name>='044_')`).Scan(&unchanged); err != nil || !unchanged {
		t.Fatal("workflow review or credential maintenance migrated the application")
	}
	journal := filepath.Join(state, "backup", "journal.json")
	if err := os.WriteFile(journal, []byte("unfinished"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := runInstallationCLI(binary, env, "", "-workflow-preflight", report+".blocked"); err == nil {
		t.Fatal("workflow review inspected an unresolved restore")
	}
	if _, err := os.Lstat(report + ".blocked"); !os.IsNotExist(err) {
		t.Fatal("workflow review published evidence from an unresolved restore")
	}
	if data, err := os.ReadFile(journal); err != nil || string(data) != "unfinished" {
		t.Fatal("workflow review changed restore evidence")
	}
	if _, err := os.Lstat(filepath.Join(state, "maintenance")); !os.IsNotExist(err) {
		t.Fatal("workflow review published an admission decision")
	}
}

func TestReviewedCredentialLifecycleCLI(t *testing.T) {
	binary, env, db := installationFixture(t)
	ctx := context.Background()
	old := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{3}, 32))
	active := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{4}, 32))
	t.Setenv("FREEFSM_CREDENTIAL_KEYS", old)
	original, err := credentials.Seal("retained-canary")
	if err != nil {
		t.Fatal(err)
	}
	const legacy = " pre-v1 $credential \"canary\" "
	// Model the pre-company_id SMTP column; credential maintenance must not
	// upgrade the schema or create product Role/audit records.
	if _, err := db.Exec(ctx, `CREATE TABLE company_settings(id bigint PRIMARY KEY,smtp_password text NOT NULL, comment text DEFAULT 'historical')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO company_settings(id,smtp_password) VALUES(1,$1),(2,$2),(3,''),(4,$3)`, legacy, original, "second-canary"); err != nil {
		t.Fatal(err)
	}
	run := func(action, keys, input string, success bool) []byte {
		t.Helper()
		ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		var args []string
		if action != "" {
			args = []string{"-credentials", action}
		}
		cmd := exec.CommandContext(ctx, binary, args...)
		cmd.Dir = filepath.Dir(binary)
		cmd.Env = append(env, "FREEFSM_CREDENTIAL_KEYS="+keys)
		cmd.Stdin = strings.NewReader(input)
		var out, diagnostics bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &diagnostics
		err := cmd.Run()
		text := out.String() + diagnostics.String()
		for _, sensitive := range []string{legacy, "second-canary", "retained-canary", original, old, active} {
			if strings.Contains(text, sensitive) {
				t.Fatal("credential CLI disclosed private data")
			}
		}
		if (err == nil) != success || ctx.Err() != nil {
			t.Fatalf("action %q: %v; %s", action, err, text)
		}
		if !success {
			return []byte(text)
		}
		return out.Bytes()
	}
	values := func() []string {
		t.Helper()
		var result []string
		if err := db.QueryRow(ctx, `SELECT array_agg(smtp_password ORDER BY id) FROM company_settings WHERE comment='historical'`).Scan(&result); err != nil || len(result) != 4 {
			t.Fatalf("credential rows or historical facts missing: %v", err)
		}
		return result
	}
	assertOriginal := func() {
		t.Helper()
		v := values()
		if v[0] != legacy || v[1] != original || v[2] != "" || v[3] != "second-canary" {
			t.Fatal("failed operation altered original rows")
		}
	}
	ring := active + "," + old
	var stateDir string
	for _, value := range env {
		if dir, ok := strings.CutPrefix(value, "FREEFSM_STATE_DIR="); ok {
			stateDir = dir
		}
	}
	control, err := instancecontrol.New(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	unlock, err := control.OperationLock()
	if err != nil {
		t.Fatal(err)
	}
	busy := run("rotate", ring, "", false)
	unlock()
	if !bytes.Contains(busy, []byte(instancecontrol.ErrOperationBusy.Error())) {
		t.Fatal("command bypassed backup operation lock")
	}
	// A closed installation can only reopen through verified startup. Exercise
	// it separately from the never-started legacy installation below.
	closedDir := t.TempDir()
	closedControl, err := instancecontrol.New(closedDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := closedControl.KeepClosed(); err != nil {
		t.Fatal(err)
	}
	originalEnv := env
	env = append(env, "FREEFSM_STATE_DIR="+closedDir)
	closed := run("inventory", ring, "", false)
	env = originalEnv
	if !bytes.Contains(closed, []byte(instancecontrol.ErrMaintenance.Error())) {
		t.Fatal("command bypassed persistent maintenance marker")
	}
	if _, err := os.Stat(filepath.Join(closedDir, "maintenance")); err != nil {
		t.Fatal("command removed persistent maintenance marker")
	}
	// A restore can crash after publishing its journal but before publishing
	// the maintenance marker. The CLI must not initiate recovery or proceed.
	backupState := filepath.Join(stateDir, "backup")
	if err := os.MkdirAll(backupState, 0700); err != nil {
		t.Fatal(err)
	}
	// Completed legacy restores retained the generation but removed their
	// journal and maintenance marker. Corrupt or pending evidence still blocks.
	generation := filepath.Join(backupState, "schema-generation.json")
	if err := os.WriteFile(generation, []byte(`"invalid"`), 0600); err != nil {
		t.Fatal(err)
	}
	run("inventory", ring, "", false)
	generationData := []byte(`"` + strings.Repeat("ab", 32) + `"`)
	if err := os.WriteFile(generation, generationData, 0600); err != nil {
		t.Fatal(err)
	}
	pending := filepath.Join(backupState, "pending-activity.json")
	if err := os.WriteFile(pending, []byte("pending"), 0600); err != nil {
		t.Fatal(err)
	}
	run("inventory", ring, "", false)
	if err := os.Remove(pending); err != nil {
		t.Fatal(err)
	}
	journal := filepath.Join(backupState, "journal.json")
	if err := os.WriteFile(journal, []byte("synthetic-crash-marker"), 0600); err != nil {
		t.Fatal(err)
	}
	if output, err := runInstallationCLI(binary, env, "", "-credentials="); err == nil || !bytes.Contains(output, []byte("select a credentials operation")) || bytes.Contains(output, []byte("starting freefsm")) {
		t.Fatal("explicit empty credentials flag reached startup")
	}
	if failure := run("inventory", ring, "", false); !bytes.Contains(failure, []byte("backup recovery required")) {
		t.Fatal("CLI did not identify a pending restore before maintenance")
	}
	if content, err := os.ReadFile(journal); err != nil || string(content) != "synthetic-crash-marker" {
		t.Fatal("CLI altered pending restore evidence")
	}
	if err := os.Remove(journal); err != nil {
		t.Fatal(err)
	}
	if failure := run("", ring, "", false); !bytes.Contains(failure, []byte("-credentials inventory")) {
		t.Fatal("normal startup did not reject unresolved legacy row with remediation")
	}
	if _, err := os.Lstat(filepath.Join(stateDir, "maintenance")); !os.IsNotExist(err) {
		t.Fatal("legacy credential rejection left the operator locked out of remediation")
	}
	var untouched bool
	if err := db.QueryRow(ctx, `SELECT to_regclass('schema_migrations') IS NULL`).Scan(&untouched); err != nil || !untouched {
		t.Fatal("startup mutated migration state")
	}
	makeReview := func() []database.LegacyCredentialReview {
		t.Helper()
		var inventory []database.CredentialStatus
		if err := json.Unmarshal(run("inventory", ring, "", true), &inventory); err != nil || len(inventory) != 4 {
			t.Fatal("incomplete inventory")
		}
		var result []database.LegacyCredentialReview
		for _, row := range inventory {
			if row.State == "requires-provenance" {
				result = append(result, database.LegacyCredentialReview{ID: row.ID, Revision: row.Revision, Source: "pre-v1-smtp-plaintext", ExpectedPassword: map[int64]string{1: legacy, 4: "second-canary"}[row.ID]})
			}
		}
		return result
	}
	encode := func(r []database.LegacyCredentialReview) string {
		b, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	r := makeReview()
	if len(r) != 2 {
		t.Fatal("expected two unresolved rows")
	}
	run("rotate", ring, "", false)
	run("migrate", ring, encode(r[:1]), false)
	// These rows were inserted in one transaction; xmin alone cannot bind
	// the review to the intended row.
	originalRevision := r[0].Revision
	r[0].Revision = r[1].Revision
	run("migrate", ring, encode(r), false)
	r[0].Revision = originalRevision
	r[1].ExpectedPassword = "attempted-replacement"
	run("migrate", ring, encode(r), false)
	assertOriginal()
	r = makeReview()
	if _, err := db.Exec(ctx, `UPDATE company_settings SET comment=comment WHERE id=4`); err != nil {
		t.Fatal(err)
	}
	run("migrate", ring, encode(r), false)
	assertOriginal()
	r = makeReview()
	run("migrate", active, encode(r), false) // Another row still needs the old key.
	assertOriginal()
	if _, err := db.Exec(ctx, `CREATE FUNCTION refuse_last_update() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'second-canary'; END $$;
		CREATE TRIGGER refuse_last_update BEFORE UPDATE ON company_settings FOR EACH ROW WHEN (OLD.id=4) EXECUTE FUNCTION refuse_last_update()`); err != nil {
		t.Fatal(err)
	}
	run("migrate", ring, encode(r), false)
	assertOriginal()
	if _, err := db.Exec(ctx, `DROP TRIGGER refuse_last_update ON company_settings`); err != nil {
		t.Fatal(err)
	}
	run("migrate", ring, encode(r), true)
	if data, err := os.ReadFile(generation); err != nil || !bytes.Equal(data, generationData) {
		t.Fatal("credential maintenance changed the legacy restore generation")
	}
	run("migrate", ring, encode(r), false) // A completed review cannot replay.
	if values()[1] != original {
		t.Fatal("legacy migration rewrote an already-encrypted row")
	}
	run("verify-active", ring, "", false)
	run("rotate", ring, "", true)
	run("verify-active", active, "", true)
	before := values()
	run("rotate", active, "", true)
	t.Setenv("FREEFSM_CREDENTIAL_KEYS", active)
	for i, stored := range values() {
		want := []string{legacy, "retained-canary", "", "second-canary"}[i]
		plain, err := credentials.OpenActive(stored)
		if err != nil || plain != want || stored != before[i] {
			t.Fatal("rotation failed exact-byte preservation or rewrote an active row")
		}
	}
	// Even an exact-match review cannot reinterpret an unreadable envelope.
	for _, malformed := range []string{original, "aesgcm:future:opaque", " AESGCM:v2:unknown", " AESGCM:V1", " AESGCM:" + strings.Repeat("a", 48)} {
		if _, err := db.Exec(ctx, `UPDATE company_settings SET smtp_password=$1 WHERE id=4`, malformed); err != nil {
			t.Fatal(err)
		}
		var inventory []database.CredentialStatus
		if err := json.Unmarshal(run("inventory", active, "", true), &inventory); err != nil || inventory[3].State != "unreadable-envelope" {
			t.Fatal("unrecognized envelope not identified")
		}
		forged := database.LegacyCredentialReview{ID: 4, Revision: inventory[3].Revision, Source: "pre-v1-smtp-plaintext", ExpectedPassword: malformed}
		run("migrate", active, encode([]database.LegacyCredentialReview{forged}), false)
		if values()[3] != malformed {
			t.Fatal("reserved envelope changed")
		}
	}
	if _, err := db.Exec(ctx, `ALTER TABLE company_settings RENAME smtp_password TO smtp_unmapped`); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"", "inventory", "rotate", "verify-active"} {
		if failure := run(action, active, "", false); !bytes.Contains(failure, []byte("mapping is unresolved")) {
			t.Fatalf("%q treated an unmapped SMTP schema as an empty credential inventory", action)
		}
	}
}
