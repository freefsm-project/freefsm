package database

import (
	"context"
	"errors"
	"io/fs"
	"strings"

	"github.com/jackc/pgx/v5"
)

// A function can be replaced in place without changing its OID. Compare its
// stored PL/pgSQL source with the shipped definition without firing a probe
// INSERT on an installation. Allow checkout line endings to differ.
func authorizationPermissionBody() (string, error) {
	sql, err := fs.ReadFile(MigrationFS(), "055_authorization_expansion.up.sql")
	if err != nil {
		return "", err
	}
	_, rest, found := strings.Cut(string(sql), "CREATE FUNCTION authorization_new_permission() RETURNS trigger LANGUAGE plpgsql AS $$")
	body, _, closed := strings.Cut(rest, "$$;")
	if !found || !closed || body == "" {
		return "", errors.New("cannot identify the shipped authorization_new_permission definition")
	}
	return strings.ReplaceAll(body, "\r\n", "\n"), nil
}

type grantQuery interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

// CheckRestoredAuthorizationGrants verifies the public generation under
// exclusive maintenance. Legacy backups can predate the migration ledger.
// An archive supplies ledger rows but cannot remove the local 055 function
// from the trusted schema by omitting a checkpoint.
func CheckRestoredAuthorizationGrants(ctx context.Context, c *pgx.Conn) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	tx, err := c.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return err
	}
	defer tx.Rollback(context.WithoutCancel(ctx))
	if _, err := tx.Exec(ctx, `SET LOCAL search_path = public, pg_temp`); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `SET LOCAL row_security = off`); err != nil {
		return err
	}
	var ledger, expanded bool
	if err := tx.QueryRow(ctx, `SELECT to_regclass('public.schema_migrations') IS NOT NULL,
		to_regprocedure('public.authorization_new_permission()') IS NOT NULL`).Scan(&ledger, &expanded); err != nil {
		return err
	}
	if !ledger {
		if expanded {
			return errors.New("authorization grant preflight: missing public migration ledger for installed authorization_new_permission")
		}
		return nil
	}
	return checkAuthorizationGrants(ctx, tx, expanded)
}

// The caller has established the migration ledger. A pre-expansion installation
// has no catalog; never derive its grants from legacy labels or fresh defaults.
func checkInstalledAuthorizationGrants(ctx context.Context, q grantQuery) error {
	return checkAuthorizationGrants(ctx, q, false)
}

func checkAuthorizationGrants(ctx context.Context, q grantQuery, requireExpansion bool) error {
	var installed bool
	if err := q.QueryRow(ctx, `SELECT EXISTS(SELECT FROM schema_migrations WHERE name='055_authorization_expansion')`).Scan(&installed); err != nil {
		return errors.New("authorization grant preflight unavailable; review migration ledger and read access")
	}
	if !installed {
		if requireExpansion {
			return errors.New("authorization grant preflight: installed authorization_new_permission requires the 055 migration checkpoint")
		}
		return nil
	}
	body, err := authorizationPermissionBody()
	if err != nil {
		return err
	}
	var visible, trigger, identity, grants, arbiter bool
	if err := q.QueryRow(ctx, installedAuthorizationGrants, body).Scan(&visible, &trigger, &identity, &grants, &arbiter); err != nil || !visible {
		return errors.New("authorization grant preflight unavailable; review installed 055 schema and unfiltered read access")
	}
	if !trigger {
		return errors.New("authorization grant preflight: review missing, disabled or altered authorization_new_permission trigger and function")
	}
	if !identity {
		return errors.New("authorization grant preflight: review protected Administrator identity; expected only Role ID 1 named Administrator")
	}
	if !grants {
		return errors.New("authorization grant preflight: review protected Administrator grants; expected exactly the broadest scope per installed permission")
	}
	if !arbiter {
		return errors.New("authorization grant preflight: review authorization_protected_grant_action; authorization_new_permission requires a usable unique index on (role_id, permission) WHERE role_id=1")
	}
	return nil
}

// Match 055's A > J > C > O ordering. Configuration and sealed permissions
// have a single scope; there is no ordering between U and S. Compare both
// directions, including multiplicity, without loading nonprotected grants.
const installedAuthorizationGrants = `WITH required AS (
	SELECT permission, array_agg(scope ORDER BY CASE scope
		WHEN 'A' THEN 0 WHEN 'J' THEN 1 WHEN 'C' THEN 2 WHEN 'O' THEN 3 ELSE 4 END) AS scopes
	FROM authorization_permissions GROUP BY permission
), recorded AS (
	SELECT permission, array_agg(scope) AS scopes FROM authorization_grants WHERE role_id=1 GROUP BY permission
)
SELECT
	(SELECT count(*)=3 FROM pg_class
		WHERE oid IN ('authorization_roles'::regclass,'authorization_permissions'::regclass,'authorization_grants'::regclass)
		AND relnamespace=current_schema()::regnamespace AND NOT row_security_active(oid)),
	EXISTS(SELECT FROM pg_trigger t JOIN pg_proc p ON p.oid=t.tgfoid
		JOIN pg_language l ON l.oid=p.prolang
		WHERE t.tgrelid='authorization_permissions'::regclass AND t.tgname='authorization_new_permission'
		-- AFTER INSERT FOR EACH ROW, unconditional and active for application writes.
		AND t.tgtype=5 AND NOT t.tgisinternal AND t.tgqual IS NULL AND t.tgnargs=0 AND t.tgconstraint=0
		AND t.tgenabled IN ('O','A') AND current_setting('session_replication_role') <> 'replica'
		AND p.pronamespace=current_schema()::regnamespace AND p.proname='authorization_new_permission'
		AND p.pronargs=0 AND p.prorettype='trigger'::regtype AND l.lanname='plpgsql'
		AND p.provolatile='v' AND NOT p.prosecdef AND p.proconfig IS NULL
		AND replace(p.prosrc,E'\r\n',E'\n')=$1),
	(SELECT count(*)=1 AND bool_and(id=1 AND protected AND name='Administrator')
		FROM authorization_roles WHERE protected OR id=1),
	EXISTS(SELECT FROM required WHERE permission='administration' AND scopes=ARRAY['S'])
	AND NOT EXISTS(SELECT FROM required r FULL JOIN recorded g USING(permission)
		WHERE r.permission IS NULL OR g.scopes IS DISTINCT FROM ARRAY[r.scopes[1]]
		OR NOT (r.scopes <@ ARRAY['A','J','C','O'] OR r.scopes IN (ARRAY['U'],ARRAY['S']))),
	-- ON CONFLICT infers its arbiter by key columns and predicate. Index
	-- names, key order and INCLUDE columns do not affect inference.
	EXISTS(SELECT FROM pg_index i
		JOIN pg_attribute a ON a.attrelid=i.indrelid AND NOT a.attisdropped
			AND a.attnum IN (i.indkey[0],i.indkey[1])
		WHERE i.indrelid='authorization_grants'::regclass
			AND i.indisunique AND i.indimmediate AND i.indisvalid AND i.indisready AND i.indislive
			AND i.indnkeyatts=2 AND a.attname IN ('role_id','permission')
			-- pg_get_expr respects quote_all_identifiers.
			AND pg_get_expr(i.indpred,i.indrelid,true) IN ('role_id = 1','"role_id" = 1')
		GROUP BY i.indexrelid HAVING count(*)=2)`
