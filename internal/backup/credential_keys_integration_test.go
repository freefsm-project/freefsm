package backup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/freefsm-project/freefsm/internal/credentials"
	"github.com/freefsm-project/freefsm/internal/database"
	"github.com/freefsm-project/freefsm/internal/emailpolicy"
)

func credentialRestoreFixture(t *testing.T) (*Manager, *database.DB) {
	t.Helper()
	m, db := preflightFixture(t)
	ctx := context.Background()
	startup, err := m.BeginStartup(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer startup.Close()
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if err := emailpolicy.Import(ctx, tx, m.cfg.Control.LegacyEmailDisabled); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	m.cfg.Control.SetEmailPolicy(func(ctx context.Context) (bool, error) {
		p, err := m.currentEmailPolicy(ctx)
		return p.Enabled, err
	})
	if err := startup.Finish(ctx); err != nil {
		t.Fatal(err)
	}
	return m, db
}

func TestRestorePreflightRequiresOriginalProviderKeys(t *testing.T) {
	const oldKey = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
	const activeKey = "AQAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
	const password = "previous-installation-smtp-canary"
	const archivePassword = "independent archive password"
	src, sourceDB := credentialRestoreFixture(t)
	dst, destinationDB := credentialRestoreFixture(t)
	ctx := context.Background()
	var sourceRole, destinationRole string
	if err := sourceDB.Pool.QueryRow(ctx, "SELECT current_user").Scan(&sourceRole); err != nil {
		t.Fatal(err)
	}
	if err := destinationDB.Pool.QueryRow(ctx, "SELECT current_user").Scan(&destinationRole); err != nil || sourceRole == destinationRole {
		t.Fatal("fixture requires independent database roles")
	}
	t.Setenv("FREEFSM_CREDENTIAL_KEYS", oldKey)
	encrypted, err := credentials.Seal(password)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sourceDB.Pool.Exec(ctx, `UPDATE company_settings SET smtp_password=$1,business_name='reviewed-company-marker'`, encrypted); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src.cfg.UploadDir, "reviewed-file"), []byte("reviewed"), 0600); err != nil {
		t.Fatal(err)
	}
	// Format 1 predates manifest credential inventories. Its authenticated
	// dump must receive the same review as one produced by the current writer.
	dir := t.TempDir()
	man, err := src.capture(ctx, dir, "previous installation")
	if err != nil {
		t.Fatal(err)
	}
	if len(man.ProviderCredentials) != 1 || man.ProviderCredentials[0] != encrypted {
		t.Fatal("capture inventory did not match the archived credential")
	}
	man.ProviderCredentials = nil
	if err := seal(t.Context(), dir, archivePassword, man); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FREEFSM_CREDENTIAL_KEYS", activeKey)
	original, err := credentials.Seal("destination-smtp-canary")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := destinationDB.Pool.Exec(ctx, `UPDATE company_settings SET smtp_password=$1`, original); err != nil {
		t.Fatal(err)
	}
	destOnly := filepath.Join(dst.cfg.UploadDir, "destination-only")
	if err := os.WriteFile(destOnly, []byte("before restore"), 0600); err != nil {
		t.Fatal(err)
	}
	stage := func(t *testing.T) Operation {
		t.Helper()
		reader, err := os.Open(filepath.Join(dir, "archive.age"))
		if err != nil {
			t.Fatal(err)
		}
		defer reader.Close()
		op, err := dst.StageUpload(ctx, 1, reader, archivePassword)
		if err != nil {
			t.Fatal(err)
		}
		return awaitOperation(t, dst, 1, op.ID)
	}
	assertDestinationIntact := func(t *testing.T) {
		t.Helper()
		var stored string
		if err := destinationDB.Pool.QueryRow(ctx, `SELECT smtp_password FROM company_settings`).Scan(&stored); err != nil || stored != original {
			t.Fatal("rejection changed destination settings")
		}
		if content, err := os.ReadFile(destOnly); err != nil || string(content) != "before restore" || dst.cfg.Control.EmailDisabled() {
			t.Fatal("rejection changed destination files or mail gate")
		}
		if _, err := os.Stat(filepath.Join(dst.cfg.UploadDir, "reviewed-file")); !os.IsNotExist(err) {
			t.Fatal("failed restore left a source file behind")
		}
	}
	replacing := false
	dst.checkpoint = func(phase string) error {
		if phase == "replacing-durable" || phase == "database-dropped" {
			replacing = true
		}
		return nil
	}
	for _, key := range []string{"", activeKey} {
		t.Setenv("FREEFSM_CREDENTIAL_KEYS", key)
		op := stage(t)
		if op.Phase != "failed" || op.Failure.Category != FailureProviderKey || !strings.Contains(op.Error, "FREEFSM_CREDENTIAL_KEYS") {
			t.Fatal("unusable encrypted archive was not rejected during review with operator remediation")
		}
		diagnostic, err := os.ReadFile(filepath.Join(dst.root, "last-failure.json"))
		if err != nil {
			t.Fatal(err)
		}
		status, err := json.Marshal(op)
		if err != nil {
			t.Fatal(err)
		}
		for _, secret := range []string{password, archivePassword, original, encrypted, oldKey, activeKey} {
			if strings.Contains(string(diagnostic), secret) || strings.Contains(string(status), secret) {
				t.Fatal("archive validation disclosed credential material")
			}
		}
		assertDestinationIntact(t)
		if replacing {
			t.Fatal("unavailable key reached destructive restore during review")
		}
	}
	restore := func(t *testing.T, op Operation) Operation {
		t.Helper()
		if op.Phase != "ready" {
			t.Fatal("compatible archive did not reach review")
		}
		r, err := dst.StartRestore(ctx, 1, op.ID, "Destination", "Destination")
		if err != nil {
			t.Fatal(err)
		}
		return awaitOperation(t, dst, 1, r.ID)
	}
	ring := activeKey + "," + oldKey
	t.Setenv("FREEFSM_CREDENTIAL_KEYS", ring)
	op := stage(t)
	t.Setenv("FREEFSM_CREDENTIAL_KEYS", activeKey)
	if result := restore(t, op); result.Phase != "failed" || result.Failure.Category != FailureProviderKey {
		t.Fatal("restore did not recheck reviewed payload keys")
	}
	assertDestinationIntact(t)
	if replacing {
		t.Fatal("key loss after review reached destructive restore")
	}
	t.Setenv("FREEFSM_CREDENTIAL_KEYS", ring)
	op = stage(t)
	data := filepath.Join(dst.jobs[op.ID].dir, "data.sql")
	if err := os.WriteFile(data, []byte("-- changed after review\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if result := restore(t, op); result.Phase != "failed" || result.Failure.Category != FailureArchiveIntegrity {
		t.Fatal("restore accepted changed staged data")
	}
	assertDestinationIntact(t)
	if replacing {
		t.Fatal("changed staged data passed the destructive restore boundary")
	}
	for _, kind := range []string{"database", "file"} {
		t.Run("changed-after-replacing-durable-"+kind, func(t *testing.T) {
			op := stage(t)
			dir := dst.jobs[op.ID].dir
			changed := false
			dst.checkpoint = func(phase string) error {
				if phase != "replacing-durable" {
					return nil
				}
				changed = true
				if kind == "file" {
					return os.WriteFile(filepath.Join(dir, "uploads", "reviewed-file"), []byte("modified"), 0600)
				}
				p := filepath.Join(dir, "data.sql")
				sql, err := os.ReadFile(p)
				if err != nil {
					return err
				}
				if !bytes.Contains(sql, []byte("reviewed-company-marker")) {
					return errors.New("fixture missing business marker")
				}
				return os.WriteFile(p, bytes.ReplaceAll(sql, []byte("reviewed-company-marker"), []byte("modified-company-marker")), 0600)
			}
			result := restore(t, op)
			if !changed || result.Phase != "failed" || result.Failure.Category != FailureArchiveIntegrity {
				t.Fatal("restore did not roll back a changed staged " + kind)
			}
			assertDestinationIntact(t)
			dst.checkpoint = nil
		})
	}
	t.Run("installed-bytes-changed-after-protection", func(t *testing.T) {
		defer func() { dst.checkpoint = nil }()
		changed, committed := false, false
		dst.checkpoint = func(phase string) error {
			switch phase {
			case "protections-applied":
				// Same length as "reviewed"; only the fresh digest distinguishes it.
				if err := os.WriteFile(filepath.Join(dst.cfg.UploadDir, "reviewed-file"), []byte("modified"), 0600); err != nil {
					return err
				}
				changed = true
			case "committed-durable":
				committed = true
			}
			return nil
		}
		result := restore(t, stage(t))
		if !changed || committed || result.Phase != "failed" || result.Failure.Category != FailureArchiveIntegrity {
			t.Fatalf("installed bytes changed: changed=%v committed=%v phase=%s category=%s", changed, committed, result.Phase, result.Failure.Category)
		}
		assertDestinationIntact(t)
	})
	// Even independently decryptable ciphertext must agree with the actual
	// reviewed payload. Exercise the post-apply check and ordinary rollback.
	injected := false
	dst.checkpoint = func(phase string) error {
		if phase == "database-post-data" && !injected {
			injected = true
			_, err := destinationDB.Pool.Exec(ctx, `UPDATE company_settings SET smtp_password=$1`, original)
			return err
		}
		return nil
	}
	if result := restore(t, stage(t)); !injected || result.Phase != "failed" || result.Failure.Category != FailureArchiveIntegrity {
		t.Fatal("restored payload discrepancy was not rejected")
	}
	assertDestinationIntact(t)
	dst.checkpoint = nil
	if result := restore(t, stage(t)); result.Phase != "complete" {
		t.Fatalf("restore failed: %s", result.Failure.Category)
	}
	var stored string
	if err := destinationDB.Pool.QueryRow(ctx, `SELECT smtp_password FROM company_settings`).Scan(&stored); err != nil || stored != encrypted {
		t.Fatal("restored database does not retain archived ciphertext")
	}
	if value, err := credentials.Open(stored); err != nil || value != password || os.Getenv("FREEFSM_CREDENTIAL_KEYS") != ring {
		t.Fatal("restored credential or destination key configuration changed")
	}
	if _, err := os.Stat(destOnly); !os.IsNotExist(err) || !crashEmailDisabled(t, dst) || !dst.cfg.Control.EmailDisabled() {
		t.Fatal("successful restore did not replace destination files and gate mail")
	}
	var restoredRole string
	if err := destinationDB.Pool.QueryRow(ctx, "SELECT current_user").Scan(&restoredRole); err != nil || restoredRole != destinationRole {
		t.Fatal("restore changed destination database authority")
	}
}

func TestStagedCredentialInventory(t *testing.T) {
	t.Setenv("FREEFSM_CREDENTIAL_KEYS", "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=")
	a, err := credentials.Seal("first")
	if err != nil {
		t.Fatal(err)
	}
	b, err := credentials.Seal("second")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name              string
		fields, inventory []string
		want              FailureCategory
	}{
		{"reordered-with-duplicates", []string{a, b, a}, []string{a, a, b}, ""},
		{"older-omitted-inventory", []string{a}, nil, ""},
		{"postgres-copy-escapes", []string{`\141\x65` + a[2:], `\N`, ""}, []string{a}, ""},
		{"explicit-empty-inventory", []string{a}, []string{}, FailureArchiveIntegrity},
		{"missing-duplicate", []string{a, a}, []string{a}, FailureArchiveIntegrity},
		{"extra-entry", []string{a}, []string{a, b}, FailureArchiveIntegrity},
		{"legacy-plaintext", []string{"legacy-secret"}, nil, FailureProviderFormat},
		{"literal-backslash-N-not-null", []string{`\\N`}, nil, FailureProviderFormat},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			sql := "COPY public.company_settings (smtp_password) FROM stdin;\n" + strings.Join(tc.fields, "\n") + "\n\\.\n"
			if err := os.WriteFile(filepath.Join(dir, "data.sql"), []byte(sql), 0600); err != nil {
				t.Fatal(err)
			}
			m := manifest{ProviderCredentials: tc.inventory}
			_, err := validatePayload(context.Background(), dir, &m, nil)
			if tc.want == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || buildDiagnostic(err, "validating").Failure.Category != tc.want {
				t.Fatal("unexpected review outcome")
			}
		})
	}
}

func TestRestoreRechecksReviewedFileBytes(t *testing.T) {
	dir := t.TempDir()
	uploads := filepath.Join(dir, "uploads")
	if err := os.Mkdir(uploads, 0700); err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(dir, "data.sql")
	if err := os.WriteFile(data, nil, 0600); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(uploads, "file")
	if err := os.WriteFile(file, []byte("reviewed"), 0600); err != nil {
		t.Fatal(err)
	}
	dataDigest, err := digestFile(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	fileDigest, err := digestFile(t.Context(), file)
	if err != nil {
		t.Fatal(err)
	}
	j := job{dir: dir, dataDigest: dataDigest, manifest: manifest{Payloads: []payload{{Name: "uploads/file", Size: 8, SHA256: fileDigest}}}}
	if err := j.verifyStagedData(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("replaced"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := j.verifyStagedData(context.Background()); err == nil || buildDiagnostic(err, "recovery-copy").Failure.Category != FailureArchiveIntegrity {
		t.Fatal("changed staged File bytes passed execution-time validation")
	}
}

func TestCredentialManifestNullIsNotAbsent(t *testing.T) {
	var m manifest
	if err := json.Unmarshal([]byte(`{"provider_credentials":null}`), &m); err == nil || buildDiagnostic(err, "validating").Failure.Category != FailureArchiveFormat {
		t.Fatal("explicit null inventory was accepted")
	}
	if err := json.Unmarshal([]byte(`{}`), &m); err != nil || m.ProviderCredentials != nil {
		t.Fatal("older missing inventory was rejected")
	}
	if err := json.Unmarshal([]byte(`{"provider_credentials":[]}`), &m); err != nil || m.ProviderCredentials == nil {
		t.Fatal("explicit empty inventory lost its meaning")
	}
}

func TestBackupLargeUnresolvedCredentialPreserved(t *testing.T) {
	m, db := preflightFixture(t)
	ctx := context.Background()
	if _, err := db.Pool.Exec(ctx, `UPDATE company_settings SET smtp_password=repeat('L',$1)`, maxManifest+1); err != nil {
		t.Fatal(err)
	}
	op, err := m.StartBackup(1, "large legacy credential", "unrelated archive password")
	if err != nil {
		t.Fatal(err)
	}
	if op = awaitOperation(t, m, 1, op.ID); op.Phase != "complete" {
		t.Fatalf("legacy backup failed: %s", op.Failure.Category)
	}
	reader, _, _, err := m.OpenDownload(1, op.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	s, err := m.StageUpload(ctx, 1, reader, "unrelated archive password")
	if err != nil {
		t.Fatal(err)
	}
	s = awaitOperation(t, m, 1, s.ID)
	if s.Phase != "failed" || s.Failure.Category != FailureProviderFormat {
		t.Fatalf("legacy restore: %s %s", s.Phase, s.Failure.Category)
	}
	var intact bool
	if err := db.Pool.QueryRow(ctx, `SELECT smtp_password=repeat('L',$1) FROM company_settings`, maxManifest+1).Scan(&intact); err != nil || !intact {
		t.Fatal("legacy value not preserved")
	}
}

func TestEscapedCredentialPayloadExceedsManifestBudget(t *testing.T) {
	t.Setenv("FREEFSM_CREDENTIAL_KEYS", "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=")
	value, err := credentials.Seal(strings.Repeat("p", 6<<20))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	// The encoded DB field exceeds 32 MiB; the decoded value fits easily in
	// both the original manifest and PostgreSQL. Offset the first escape so
	// it straddles the streaming decoder's 64 KiB boundary.
	const hex = "0123456789abcdef"
	var sql strings.Builder
	sql.WriteString("COPY public.company_settings (smtp_password) FROM stdin;\n")
	sql.WriteByte(value[0])
	for i := 1; i < len(value); i++ {
		ch := value[i]
		sql.WriteString(`\x`)
		sql.WriteByte(hex[ch>>4])
		sql.WriteByte(hex[ch&15])
	}
	sql.WriteString("\n\\.\n")
	if sql.Len() <= maxManifest {
		t.Fatal("fixture below budget")
	}
	if err := os.WriteFile(filepath.Join(dir, "data.sql"), []byte(sql.String()), 0600); err != nil {
		t.Fatal(err)
	}
	m := manifest{ProviderCredentials: []string{value}}
	if _, err = validatePayload(context.Background(), dir, &m, nil); err != nil {
		t.Fatal(err)
	}
}

func TestOptionalCredentialInventoryYieldsToManifestBudget(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "database.dump"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	items, err := inventory(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	// The inventory alone fits the metadata budget. The rest of the
	// authenticated manifest takes the combined contents over the boundary.
	m := manifest{Format: 1, Source: "fixture", BuildKind: BuildDevelopment, Version: "dev", Commit: "none", Captured: time.Now().UTC(), Payloads: items, ProviderCredentials: []string{strings.Repeat("A", maxManifest-16)}}
	if err := seal(t.Context(), dir, "archive password", m); err != nil {
		t.Fatal(err)
	}
	dest := t.TempDir()
	if err := copyFile(t.Context(), filepath.Join(dest, "archive.age"), filepath.Join(dir, "archive.age")); err != nil {
		t.Fatal(err)
	}
	decoded, err := unseal(t.Context(), dest, "archive password")
	if err != nil {
		t.Fatal(err)
	}
	if decoded.ProviderCredentials != nil || len(decoded.Payloads) != 1 || decoded.Payloads[0] != items[0] {
		t.Fatal("required manifest or payload displaced by optional inventory")
	}
}
