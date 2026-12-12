package database

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"
)

func TestCredentialMigrationRechecksConcurrentInsert(t *testing.T) {
	dsn := os.Getenv("FREEFSM_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set FREEFSM_TEST_DATABASE_URL")
	}
	db, ctx := activityMigrationDatabaseThrough048(t, dsn)
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	t.Setenv("FREEFSM_CREDENTIAL_KEYS", "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=")
	if _, err := db.Pool.Exec(ctx, `UPDATE company_settings SET smtp_password='reviewed'`); err != nil {
		t.Fatal(err)
	}
	inventory, err := db.CredentialMaintenance(ctx, "inventory", nil)
	if err != nil || len(inventory) != 1 {
		t.Fatalf("read inventory: %v", err)
	}
	review := LegacyCredentialReview{ID: inventory[0].ID, Revision: inventory[0].Revision, Source: "pre-v1-smtp-plaintext", ExpectedPassword: "reviewed"}
	writer, err := db.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Rollback(context.Background())
	if _, err := writer.Exec(ctx, `INSERT INTO company_settings(smtp_password) VALUES('not-reviewed')`); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := db.CredentialMaintenance(ctx, "migrate", []LegacyCredentialReview{review})
		done <- err
	}()
	for {
		var waiting bool
		if err := writer.QueryRow(ctx, `SELECT EXISTS (SELECT FROM pg_locks WHERE relation='company_settings'::regclass AND mode='ShareRowExclusiveLock' AND NOT granted)`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting {
			break
		}
		select {
		case <-done:
			t.Fatal("credential migration bypassed concurrent insert")
		case <-time.After(10 * time.Millisecond):
		}
	}
	if err := writer.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, errCredentialReview) {
		t.Fatalf("credential migration failed to see newly committed row: %v", err)
	}
	var unchanged bool
	if err := db.Pool.QueryRow(ctx, `SELECT array_agg(smtp_password ORDER BY id)=ARRAY['reviewed','not-reviewed'] FROM company_settings`).Scan(&unchanged); err != nil || !unchanged {
		t.Fatal("incomplete review changed data")
	}
}
