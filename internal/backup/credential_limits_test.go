package backup

import (
	"context"
	"encoding/base64"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/freefsm-project/freefsm/internal/credentials"
)

func TestArchiveIndividualCredentialBoundary(t *testing.T) {
	t.Setenv("FREEFSM_CREDENTIAL_KEYS", "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=")
	const overhead = 12 + 16 // GCM nonce and tag
	size := base64.RawStdEncoding.DecodedLen(maxArchiveCredential-len(credentialPrefix)) - overhead
	atLimit, err := credentials.Seal(strings.Repeat("p", size))
	if err != nil || len(atLimit) != maxArchiveCredential {
		t.Fatal("could not build exact-size valid fixture")
	}
	small, err := credentials.Seal("second fixture")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "data.sql")
	write := func(extra string) {
		t.Helper()
		f, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range []string{"COPY public.company_settings (smtp_password) FROM stdin;\n", atLimit, "\n", small, "\n", extra, "\\.\n"} {
			if _, err := io.WriteString(f, s); err != nil {
				f.Close()
				t.Fatal(err)
			}
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	write("")
	capture := payloadReview{capture: true}
	if err := readData(ctx, nil, path, &capture, nil); err != nil || !capture.omitInventory || len(capture.credentials) != 0 {
		t.Fatal("individually valid values did not yield a payload-only inventory")
	}
	// The prior key is second. A failed first attempt must not damage input.
	t.Setenv("FREEFSM_CREDENTIAL_KEYS", "AQAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=,AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=")
	checked := 0
	if _, err := validatePayload(ctx, dir, &manifest{}, func(_, value string) error { checked++; return nil }); err != nil || checked != 2 {
		t.Fatal("payload-only exact-limit and subsequent credentials did not verify")
	}
	// An escaped carriage return is ignored by Go's raw base64 decoder, so
	// this is still an authentic envelope, now one stored byte over the limit.
	write(atLimit + `\r` + "\n")
	capture = payloadReview{capture: true}
	err = readData(ctx, nil, path, &capture, nil)
	if !capture.omitInventory || err == nil || buildDiagnostic(err, "capturing").Failure.Category != FailureProviderSize {
		t.Fatal("capture missed oversize credential after aggregate inventory omission")
	}
	if _, err = validatePayload(ctx, dir, &manifest{}, nil); err == nil || buildDiagnostic(err, "validating").Failure.Category != FailureProviderSize {
		t.Fatal("payload-only archive allowed an oversized individual credential")
	}
}

func TestPostApplyCredentialMismatchBoundsDatabaseRead(t *testing.T) {
	m, db := preflightFixture(t)
	ctx := context.Background()
	t.Setenv("FREEFSM_CREDENTIAL_KEYS", "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=")
	want, err := credentials.Seal("reviewed")
	if err != nil {
		t.Fatal(err)
	}
	var id int64
	if err := db.Pool.QueryRow(ctx, `SELECT id FROM company_settings`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	j := job{dir: t.TempDir()}
	sql := "COPY public.company_settings (id, smtp_password) FROM stdin;\n" + strconv.FormatInt(id, 10) + "\t" + want + "\n\\.\n"
	path := filepath.Join(j.dir, "data.sql")
	if err := os.WriteFile(path, []byte(sql), 0600); err != nil {
		t.Fatal(err)
	}
	j.dataDigest, err = digestFile(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	for _, size := range []int{len(want), maxArchiveCredential + 1} {
		if _, err := db.Pool.Exec(ctx, `UPDATE company_settings SET smtp_password=repeat('x',$1)`, size); err != nil {
			t.Fatal(err)
		}
		err := m.verifyRestoredCredentials(ctx, &j)
		if err == nil || buildDiagnostic(err, "protecting-instance").Failure.Category != FailureArchiveIntegrity {
			t.Fatal("post-apply check accepted mismatched database value")
		}
	}
}

func TestArchiveCredentialSyntaxFailsDuringStreaming(t *testing.T) {
	for _, review := range []payloadReview{{}, {capture: true}, {capture: true, omitInventory: true}} {
		var field credentialField
		// Place a bad character in the second chunk. No end-of-field call or
		// key access should be necessary to reject the remaining large input.
		s := credentialPrefix + strings.Repeat("A", 64<<10) + "=" + strings.Repeat("A", 128<<10)
		var err error
		consumed := 0
		for ; consumed < len(s); consumed++ {
			if err = field.add(s[consumed], &review); err != nil {
				break
			}
		}
		if consumed >= len(s) || err == nil || buildDiagnostic(err, "validating").Failure.Category != FailureProviderFormat {
			t.Fatal("invalid base64 was not rejected before the field ended")
		}
	}
}

func TestOversizeCredentialCaptureAndReviewLeaveInstallationsIntact(t *testing.T) {
	src, sdb := credentialRestoreFixture(t)
	dst, ddb := credentialRestoreFixture(t)
	ctx := context.Background()
	const archivePassword = "independent fixture archive password"
	const sentinel = "destination preserved"
	if _, err := ddb.Pool.Exec(ctx, "UPDATE company_settings SET business_name=$1", sentinel); err != nil {
		t.Fatal(err)
	}
	if _, err := sdb.Pool.Exec(ctx, `UPDATE company_settings SET smtp_password=$1 || repeat('A',$2)`, credentialPrefix, maxArchiveCredential-len(credentialPrefix)+1); err != nil {
		t.Fatal(err)
	}
	op, err := src.StartBackup(1, "source", archivePassword)
	if err != nil {
		t.Fatal(err)
	}
	op = awaitOperation(t, src, 1, op.ID)
	if op.Phase != "failed" || op.Failure.Category != FailureProviderSize || !strings.Contains(op.Error, "32 MiB") {
		t.Fatal("oversized live value did not block archive publication actionably")
	}
	if reader, _, _, err := src.OpenDownload(1, op.ID); err == nil {
		reader.Close()
		t.Fatal("rejected capture published an archive")
	}
	// Construct a schema-compatible archive with a dump a shipped capture
	// could not have published. It must fail before destination replacement.
	dir := t.TempDir()
	if err := src.dump(ctx, dir); err != nil {
		t.Fatal(err)
	}
	dump := filepath.Join(dir, "database.dump")
	info, err := os.Stat(dump)
	if err != nil {
		t.Fatal(err)
	}
	sum, err := digestFile(t.Context(), dump)
	if err != nil {
		t.Fatal(err)
	}
	schema, err := src.prepare(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	man := manifest{Format: 1, Source: "fixture", BuildKind: BuildDevelopment, Version: "dev", Commit: "none", Captured: time.Now().UTC(), Schema: schema, Payloads: []payload{{Name: "database.dump", Size: info.Size(), SHA256: sum}}}
	if err := seal(t.Context(), dir, archivePassword, man); err != nil {
		t.Fatal(err)
	}
	reader, err := os.Open(filepath.Join(dir, "archive.age"))
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	op, err = dst.StageUpload(ctx, 1, reader, archivePassword)
	if err != nil {
		t.Fatal(err)
	}
	op = awaitOperation(t, dst, 1, op.ID)
	if op.Phase != "failed" || op.Failure.Category != FailureProviderSize || !strings.Contains(op.Error, "32 MiB") {
		t.Fatal("oversized payload reached review or lacked actionable remediation")
	}
	var intact bool
	if err := sdb.Pool.QueryRow(ctx, `SELECT smtp_password=$1 || repeat('A',$2) FROM company_settings`, credentialPrefix, maxArchiveCredential-len(credentialPrefix)+1).Scan(&intact); err != nil || !intact {
		t.Fatal("capture changed source credential")
	}
	if err := ddb.Pool.QueryRow(ctx, `SELECT business_name=$1 AND smtp_password='' FROM company_settings`, sentinel).Scan(&intact); err != nil || !intact || dst.cfg.Control.EmailDisabled() {
		t.Fatal("review changed destination state")
	}
}
