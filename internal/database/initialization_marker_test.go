package database

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestInitializationRejectsMalformedMarkers(t *testing.T) {
	for _, tc := range []struct {
		name, change string
	}{
		{"extra column", `ALTER TABLE schema_initialization ADD COLUMN notes text DEFAULT 'private data'`},
		{"extra row", `ALTER TABLE schema_initialization DROP CONSTRAINT schema_initialization_singleton_check;
			INSERT INTO schema_initialization VALUES(false,'private data')`},
		{"missing primary key", `ALTER TABLE schema_initialization DROP CONSTRAINT schema_initialization_pkey`},
		{"empty", `DELETE FROM schema_initialization`},
		{"invalid checkpoint", `UPDATE schema_initialization SET checkpoint='private data'`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			db := workflowUpgradeFixture(t, "000")
			fresh, err := db.freshInitialization(ctx, []string{"044_category_status_workflows.up.sql"})
			if err != nil || fresh == nil {
				t.Fatalf("create marker: fresh=%v err=%v", fresh, err)
			}
			if _, err := db.Pool.Exec(ctx, tc.change); err != nil {
				t.Fatal(err)
			}
			const snapshot = `SELECT coalesce(jsonb_agg(m ORDER BY singleton)::text,'[]') FROM schema_initialization m`
			var before, after string
			mustMigrationScan(t, db.Pool.QueryRow(ctx, snapshot), &before)
			err = db.Migrate(ctx, fstest.MapFS{"001_probe.up.sql": &fstest.MapFile{Data: []byte("SELECT 1")}})
			if err == nil || !strings.Contains(err.Error(), "schema_initialization requires explicit review") || strings.Contains(err.Error(), "private data") {
				t.Fatalf("expected safe marker rejection, got %v", err)
			}
			mustMigrationScan(t, db.Pool.QueryRow(ctx, snapshot), &after)
			var applied bool
			mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT FROM schema_migrations WHERE name='001_probe')`), &applied)
			if after != before || applied {
				t.Fatal("malformed marker was changed or migration advanced")
			}
		})
	}
}

// Interleave a writer between migrations without modifying migration bytes.
type initializationCutoverFS struct {
	fs.FS
	at     string
	before func() error
}

func (source initializationCutoverFS) ReadFile(name string) ([]byte, error) {
	if name == source.at {
		if err := source.before(); err != nil {
			return nil, err
		}
	}
	return fs.ReadFile(source.FS, name)
}

func TestInitialization044RechecksMarkerBeforeDrop(t *testing.T) {
	ctx := context.Background()
	db := workflowUpgradeFixture(t, "000")
	source := initializationCutoverFS{FS: MigrationFS(), at: "044_category_status_workflows.up.sql", before: func() error {
		_, err := db.Pool.Exec(ctx, `ALTER TABLE schema_initialization ADD COLUMN notes text DEFAULT 'private data'`)
		return err
	}}
	err := db.Migrate(ctx, source)
	if err == nil || !strings.Contains(err.Error(), "schema_initialization requires explicit review") {
		t.Fatalf("expected late marker rejection, got %v", err)
	}
	var retained, applied, converted bool
	mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT notes='private data',
		EXISTS(SELECT FROM schema_migrations WHERE name='044_category_status_workflows'),
		EXISTS(SELECT FROM pg_attribute WHERE attrelid='statuses'::regclass AND attname='category_key')
		FROM schema_initialization`), &retained, &applied, &converted)
	if !retained || applied || converted {
		t.Fatalf("retained=%v applied=%v converted=%v", retained, applied, converted)
	}
}

func TestInitializationStaleCheckpointAllowsReviewedCutover(t *testing.T) {
	ctx := context.Background()
	db := workflowUpgradeFixture(t)
	t.Setenv("FREEFSM_WORKFLOW_MAPPING_FILE", "")
	if _, err := db.Pool.Exec(ctx, `CREATE TABLE schema_initialization (
		singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton), checkpoint text NOT NULL);
		INSERT INTO schema_initialization(checkpoint) VALUES(repeat('a',64))`); err != nil {
		t.Fatal(err)
	}
	const name = "044_category_status_workflows.up.sql"
	data, err := fs.ReadFile(MigrationFS(), name)
	if err != nil {
		t.Fatal(err)
	}
	source := fstest.MapFS{name: &fstest.MapFile{Data: data}}
	if err := db.Migrate(ctx, source); err == nil || !strings.Contains(err.Error(), "workflow review required") {
		t.Fatalf("expected workflow review for stale checkpoint, got %v", err)
	}
	inventory, err := db.WorkflowPreflight(ctx)
	if err != nil {
		t.Fatal(err)
	}
	mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT jsonb_object_agg(s.id::text,
		CASE w.object_type WHEN 'invoice' THEN 'invoice:invoiced' WHEN 'estimate' THEN 'estimate:estimate'
		ELSE w.object_type||':pending' END)
		FROM statuses s JOIN status_workflows w ON w.id=s.workflow_id`), &inventory.Mappings)
	review, err := json.Marshal(inventory)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "review.json")
	if err := os.WriteFile(path, review, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FREEFSM_WORKFLOW_MAPPING_FILE", path)
	if err := db.Migrate(ctx, source); err != nil {
		t.Fatal(err)
	}
	var completed bool
	mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT to_regclass('schema_initialization') IS NULL
		AND EXISTS(SELECT FROM schema_migrations WHERE name='044_category_status_workflows')`), &completed)
	if !completed {
		t.Fatal("reviewed 044 did not remove the stale initialization marker")
	}
}

func TestInitializationWaitsForSeedWritersBeforeCheckpointAndCutover(t *testing.T) {
	for _, file := range []string{"035_email_auto_cc.up.sql", "044_category_status_workflows.up.sql"} {
		t.Run(file, func(t *testing.T) {
			db := workflowUpgradeFixture(t, "000")
			t.Setenv("FREEFSM_WORKFLOW_MAPPING_FILE", "")
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			between := make(chan struct{})
			resume := make(chan struct{})
			source := initializationCutoverFS{FS: MigrationFS(), at: file, before: func() error {
				close(between)
				select {
				case <-resume:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			}}
			done := make(chan error, 1)
			go func() { done <- db.Migrate(ctx, source) }()
			select {
			case <-between:
			case err := <-done:
				t.Fatalf("migration stopped before %s: %v", file, err)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			var checkpoint string
			mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT checkpoint FROM schema_initialization`), &checkpoint)
			writer, err := db.Pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer writer.Rollback(context.Background())
			var id int64
			mustMigrationScan(t, writer.QueryRow(ctx, `UPDATE statuses SET name='Operator customization'
				WHERE id=(SELECT min(id) FROM statuses) RETURNING id`), &id)
			close(resume)
			for {
				var waiting bool
				mustMigrationScan(t, writer.QueryRow(ctx, `SELECT EXISTS(SELECT FROM pg_locks
					WHERE relation='statuses'::regclass AND NOT granted
					AND pg_backend_pid()=ANY(pg_blocking_pids(pid)))`), &waiting)
				if waiting {
					break
				}
				select {
				case err := <-done:
					t.Fatalf("migration did not wait for Status writer: %v", err)
				case <-time.After(10 * time.Millisecond):
				}
			}
			if err := writer.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			err = <-done
			if err == nil || !strings.Contains(err.Error(), "workflow review required") {
				t.Fatalf("changed seed bypassed workflow review: %v", err)
			}
			var retained bool
			mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT checkpoint=$1
				AND EXISTS(SELECT FROM statuses WHERE id=$2 AND name='Operator customization')
				AND NOT EXISTS(SELECT FROM schema_migrations WHERE name=$3)
				FROM schema_initialization`, checkpoint, id, strings.TrimSuffix(file, ".up.sql")), &retained)
			if !retained {
				t.Fatal("migration changed evidence or advanced the checkpoint")
			}
			if err := db.Migrate(ctx, MigrationFS()); err == nil || !strings.Contains(err.Error(), "workflow review required") {
				t.Fatalf("restart treated changed seeds as fresh: %v", err)
			}
		})
	}
}

func TestInitializationRejectsReplacedCheckpoint(t *testing.T) {
	db := workflowUpgradeFixture(t, "000")
	ctx := context.Background()
	source := initializationCutoverFS{FS: MigrationFS(), at: "035_email_auto_cc.up.sql", before: func() error {
		tx, err := db.Pool.Begin(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback(ctx)
		if _, err := tx.Exec(ctx, `UPDATE statuses SET name='Changed seed' WHERE id=(SELECT min(id) FROM statuses)`); err != nil {
			return err
		}
		replacement, err := initializationFingerprint(ctx, tx)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE schema_initialization SET checkpoint=$1`, replacement); err != nil {
			return err
		}
		return tx.Commit(ctx)
	}}
	if err := db.Migrate(ctx, source); err == nil || !strings.Contains(err.Error(), "schema_initialization checkpoint changed") {
		t.Fatalf("replacement checkpoint accepted: %v", err)
	}
}

func TestInitializationQuotedSingletonCheck(t *testing.T) {
	db := workflowUpgradeFixture(t, "000")
	ctx := context.Background()
	config := db.Pool.Config()
	config.ConnConfig.RuntimeParams["quote_all_identifiers"] = "on"
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	quoted := &DB{Pool: pool}
	files := []string{"044_category_status_workflows.up.sql"}
	for range 2 {
		marker, err := quoted.freshInitialization(ctx, files)
		if err != nil || marker == nil {
			t.Fatalf("quoted singleton could not create or resume marker: %v", err)
		}
	}
	var expression string
	mustMigrationScan(t, pool.QueryRow(ctx, `SELECT pg_get_expr(conbin,conrelid) FROM pg_constraint
		WHERE conrelid='schema_initialization'::regclass AND contype='c'`), &expression)
	if expression != `"singleton"` {
		t.Fatalf("expected quoted singleton check, got %q", expression)
	}
}
