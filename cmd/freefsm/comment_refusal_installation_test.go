package main

import (
	"bytes"
	"context"
	"testing"
)

func TestCommentOwnershipRefusalAcrossRestarts(t *testing.T) {
	binary, env, db := pendingMigrationInstallation(t)
	// The Comment and its Customer agree, but the original author belongs to 10901.
	if _, err := db.Exec(context.Background(), `
		INSERT INTO companies(id,name,slug) VALUES(11101,'Other company','other-111');
		INSERT INTO customers(id,company_id,display_name) VALUES(11102,11101,'Private Customer 111');
		INSERT INTO comments(company_id,object_type,object_id,author_id,content)
			VALUES(11101,'customer',11102,10906,'Private Comment 111')`); err != nil {
		t.Fatal(err)
	}
	const ownership = `SELECT jsonb_build_object(
		'companies',(SELECT jsonb_agg(to_jsonb(c) ORDER BY id) FROM companies c),
		'parent',(SELECT to_jsonb(c) FROM customers c WHERE id=11102),
		'comments',(SELECT jsonb_agg(to_jsonb(c) ORDER BY id) FROM comments c))::text`
	before := migrationSnapshot(t, db, ownership)
	facts := migrationSnapshot(t, db, migrationFacts)
	ledger := migrationSnapshot(t, db, migrationLedger)
	state := t.TempDir()
	env = append(env, "FREEFSM_STATE_DIR="+state, "FREEFSM_ADDR=invalid-address")
	for attempt := 1; attempt <= 2; attempt++ {
		for _, args := range [][]string{{"-migrate"}, nil} {
			out, err := runInstallationCLI(binary, env, "", args...)
			if bytes.Contains(out, []byte("Private Comment 111")) || bytes.Contains(out, []byte("Private Customer 111")) ||
				bytes.Contains(out, []byte("reader109@example.test")) {
				t.Fatalf("attempt %d args=%v: refusal exposed private data", attempt, args)
			}
			if err == nil || !bytes.Contains(out, []byte("Comment ownership preflight")) ||
				!bytes.Contains(out, []byte("company mismatch")) || !bytes.Contains(out, []byte("review")) {
				t.Fatalf("attempt %d args=%v: expected Comment company mismatch refusal: %v: %s", attempt, args, err, out)
			}
			if !admissionClosed(state) || bytes.Contains(out, []byte("listening")) ||
				migrationSnapshot(t, db, `SELECT is_called::text FROM migration_test_worker`) != "false" {
				t.Fatalf("attempt %d args=%v: admission was not closed or export work started", attempt, args)
			}
			if migrationSnapshot(t, db, ownership) != before || migrationSnapshot(t, db, migrationFacts) != facts ||
				migrationSnapshot(t, db, migrationLedger) != ledger {
				t.Fatalf("attempt %d args=%v: refusal changed ownership evidence, installed facts or ledger", attempt, args)
			}
		}
	}
}
