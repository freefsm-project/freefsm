package database

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/freefsm-project/freefsm/internal/vocabulary"
	"github.com/jackc/pgx/v5"
)

// VocabularyPreflight is a repeatable read-only inventory. Findings identify
// records for explicit review; no definitions, references or history are inferred.
func (db *DB) VocabularyPreflight(ctx context.Context) ([]string, error) {
	tx, err := db.Pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(context.WithoutCancel(ctx))
	findings := []string{}
	for _, table := range []string{"tags", "asset_types", "asset_statuses"} {
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM information_schema.tables WHERE table_schema=current_schema() AND table_name=$1)`, table).Scan(&exists); err != nil {
			return nil, err
		}
		if !exists {
			continue
		}
		var defaultCompany int64
		if table == "tags" {
			var companies bool
			if err := tx.QueryRow(ctx, `SELECT to_regclass(current_schema()||'.companies') IS NOT NULL`).Scan(&companies); err != nil {
				return nil, err
			}
			if companies {
				if err := tx.QueryRow(ctx, `SELECT CASE WHEN count(*)=1 THEN max(id) ELSE 0 END FROM companies`).Scan(&defaultCompany); err != nil {
					return nil, err
				}
			}
		}
		var hasCompany bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM information_schema.columns WHERE table_schema=current_schema() AND table_name=$1 AND column_name='company_id')`, table).Scan(&hasCompany); err != nil {
			return nil, err
		}
		companyExpression := "$1::bigint"
		if hasCompany {
			companyExpression = "coalesce(company_id,$1)"
		}
		rows, err := tx.Query(ctx, `SELECT id,name,`+companyExpression+` FROM `+table+` ORDER BY id`, defaultCompany)
		if err != nil {
			return nil, err
		}
		type identity struct {
			Company int64
			Key     string
		}
		identities := map[identity][]int64{}
		for rows.Next() {
			var id, company int64
			var name string
			if err := rows.Scan(&id, &name, &company); err != nil {
				rows.Close()
				return nil, err
			}
			if table != "tags" {
				company = 0
			}
			if !utf8.ValidString(name) {
				findings = append(findings, fmt.Sprintf("%s unmapped legacy name encoding ID %d", table, id))
				continue
			}
			key := identity{company, vocabulary.NameKey(name)}
			identities[key] = append(identities[key], id)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
		for key, ids := range identities {
			if key.Key == "" || len(ids) > 1 {
				findings = append(findings, fmt.Sprintf("%s blank or normalized collision IDs %v", table, ids))
			}
		}
	}
	var hasLinks bool
	if err := tx.QueryRow(ctx, `SELECT to_regclass(current_schema()||'.tag_links') IS NOT NULL`).Scan(&hasLinks); err != nil {
		return nil, err
	}
	if hasLinks {
		// The polymorphic target inventory uses only tables present at that release.
		targets := []string{}
		for _, kind := range tagOwnership046Kinds {
			var exists bool
			if err := tx.QueryRow(ctx, `SELECT to_regclass(current_schema()||'.'||$1) IS NOT NULL`, kind+"s").Scan(&exists); err != nil {
				return nil, err
			}
			if exists {
				targets = append(targets, kind)
			}
		}
		// A native Lease is recognized by its applied owning migration, never
		// merely by an unknown legacy table named leases.
		var hasMigrations bool
		if err := tx.QueryRow(ctx, `SELECT to_regclass(current_schema()||'.schema_migrations') IS NOT NULL`).Scan(&hasMigrations); err != nil {
			return nil, err
		}
		if hasMigrations {
			var native bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE name='105_draft_lease_registration') AND to_regclass(current_schema()||'.leases') IS NOT NULL`).Scan(&native); err != nil {
				return nil, err
			}
			if native {
				targets = append(targets, "lease")
			}
		}
		if len(targets) > 0 {
			links, err := unmappedTagLinks(ctx, tx, targets)
			if err != nil {
				return nil, err
			}
			findings = append(findings, links...)
		}
	}
	sort.Strings(findings)
	return findings, tx.Commit(ctx)
}

var tagOwnership046Kinds = []string{"customer", "project", "job", "asset", "estimate", "invoice"}

// Match 046's lock modes and order. Conversions must be able to transfer links
// while we wait for their parent writes. Read only after the locks are granted
// and keep them through 046's historical orphan cleanup and checkpoint.
func lockAndCheckTagOwnership046(ctx context.Context, tx pgx.Tx) error {
	if _, err := tx.Exec(ctx, `
		LOCK TABLE companies IN ACCESS EXCLUSIVE MODE;
		LOCK TABLE customers, projects, jobs, assets, estimates, invoices IN SHARE ROW EXCLUSIVE MODE;
		LOCK TABLE tags, tag_links IN ACCESS EXCLUSIVE MODE`); err != nil {
		return fmt.Errorf("lock tag ownership tables: %w", err)
	}
	findings, err := unmappedTagLinks(ctx, tx, tagOwnership046Kinds)
	if err != nil {
		return err
	}
	if len(findings) != 0 {
		return fmt.Errorf("requires explicit review: %s", strings.Join(findings, "; "))
	}
	return nil
}

// Kinds are fixed schema names supplied by the caller, never stored values.
func unmappedTagLinks(ctx context.Context, tx pgx.Tx, kinds []string) ([]string, error) {
	targets := make([]string, 0, len(kinds))
	for _, kind := range kinds {
		targets = append(targets, `SELECT '`+kind+`' kind,id FROM `+kind+`s`)
	}
	rows, err := tx.Query(ctx, `SELECT l.id FROM tag_links l
		LEFT JOIN tags t ON t.id=l.tag_id
		LEFT JOIN (`+strings.Join(targets, " UNION ALL ")+`) p ON p.kind=l.object_type AND p.id=l.object_id
		WHERE t.id IS NULL OR p.id IS NULL ORDER BY l.id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (string, error) {
		var id int64
		if err := row.Scan(&id); err != nil {
			return "", err
		}
		return fmt.Sprintf("unmapped legacy tag link %d", id), nil
	})
}
