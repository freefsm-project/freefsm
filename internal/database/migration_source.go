package database

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
)

//go:embed migration_tables.sql
var migrationTables string

//go:embed migration_routines.sql
var migrationRoutines string

//go:embed migration_histories.txt
var migrationHistories string

// A historical initializer could stop partway through its sorted files;
// subsequently a candidate could commit some of the earlier missing peers
// before being interrupted. The holes left in that case must be a suffix of
// the historical holes below the observed frontier. An arbitrary deleted
// ledger row on a more recent installation is not permission to replay SQL.
func knownMigrationGaps(frontier string, gaps []string) bool {
	if len(gaps) == 0 {
		return true
	}
	for line := range strings.SplitSeq(migrationHistories, "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if frontier > fields[1] {
			continue
		}
		omitted := fields[2:]
		end, absent := slices.BinarySearch(omitted, frontier)
		if !absent && end >= len(gaps) && slices.Equal(omitted[end-len(gaps):end], gaps) {
			return true
		}
	}
	return false
}

// CheckMigrationSource checks the installed database against the production
// migration set. Partial migration sets used by historical initializers are
// deliberately not candidate manifests. Names, including same-number peers,
// identify migrations; applied names need not be a prefix of the current set.
func (db *DB) CheckMigrationSource(ctx context.Context) error {
	files, err := fs.Glob(MigrationFS(), "*.up.sql")
	if err != nil || len(files) == 0 {
		return errors.New("cannot read candidate migration inventory")
	}
	for i, name := range files {
		files[i] = strings.TrimSuffix(name, ".up.sql")
	}
	tx, err := db.Pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return err
	}
	defer tx.Rollback(context.WithoutCancel(ctx))
	var schemaWritable, hasLedger, hasUsers bool
	err = tx.QueryRow(ctx, `SELECT coalesce(has_schema_privilege(current_schema(),'CREATE'),false),
		to_regclass('schema_migrations') IS NOT NULL, to_regclass('users') IS NOT NULL`).
		Scan(&schemaWritable, &hasLedger, &hasUsers)
	if err != nil {
		return err
	}
	if !schemaWritable {
		return errors.New("migration requires CREATE privilege on the application schema")
	}
	pending, needsWorkflow := true, true
	if hasLedger {
		// Tagged installers use a text primary key. An equivalent unique,
		// non-null name is sufficient; index/constraint names are immaterial.
		var validLedger bool
		err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM pg_class c
			JOIN pg_attribute a ON a.attrelid=c.oid AND a.attname='name' AND a.attnotnull
				AND a.atttypid IN ('text'::regtype,'varchar'::regtype)
				AND a.attgenerated='' AND (a.atttypmod=-1 OR
					a.atttypmod-4 >= (SELECT max(length(n)) FROM unnest($1::text[]) n))
			JOIN pg_index i ON i.indrelid=c.oid AND i.indisunique AND i.indisvalid
				AND i.indpred IS NULL AND i.indnkeyatts=1 AND i.indkey[0]=a.attnum
			WHERE c.oid='schema_migrations'::regclass AND c.relkind='r'
			AND c.relpersistence='p' AND NOT row_security_active(c.oid)
			AND c.relnamespace=current_schema()::regnamespace)`, files).Scan(&validLedger)
		if err != nil {
			return err
		}
		if !validLedger {
			return errors.New("unsupported migration ledger: expected a durable, unfiltered application table with a unique migration name large enough for all migrations")
		}
		var unknown, initialized, usersApplied, legacyLocations, legacyItems bool
		err = tx.QueryRow(ctx, `SELECT
			EXISTS(SELECT FROM schema_migrations WHERE name IS NULL OR NOT (name=ANY($1::text[]))),
			EXISTS(SELECT FROM schema_migrations),
			EXISTS(SELECT FROM schema_migrations WHERE name='001_users'),
			EXISTS(SELECT FROM unnest($1::text[]) n WHERE NOT EXISTS(SELECT FROM schema_migrations WHERE name=n)),
			NOT EXISTS(SELECT FROM schema_migrations WHERE name='044_category_status_workflows'),
			EXISTS(SELECT FROM schema_migrations WHERE name='003_locations')
				AND NOT EXISTS(SELECT FROM schema_migrations WHERE name='058_customer_masters'),
			EXISTS(SELECT FROM schema_migrations WHERE name='004_items')
				AND NOT EXISTS(SELECT FROM schema_migrations WHERE name='058_item_facets')`, files).
			Scan(&unknown, &initialized, &usersApplied, &pending, &needsWorkflow, &legacyLocations, &legacyItems)
		if err != nil {
			return errors.New("cannot read installed migration ledger; check schema and role privileges")
		}
		if unknown {
			return errors.New("unsupported migration ledger: installed migration is unknown to this binary")
		}
		if initialized != usersApplied || usersApplied != hasUsers {
			return errors.New("unsupported application schema: users table and migration ledger disagree")
		}
		var frontier string
		var gaps []string
		err = tx.QueryRow(ctx, `WITH installed AS (SELECT coalesce(max(name COLLATE "C"),'') AS last FROM schema_migrations)
			SELECT last,ARRAY(SELECT n FROM unnest($1::text[]) AS n WHERE n COLLATE "C"<last
				AND NOT EXISTS(SELECT FROM schema_migrations WHERE name=n) ORDER BY n COLLATE "C") FROM installed`, files).Scan(&frontier, &gaps)
		if err != nil {
			return err
		}
		if !knownMigrationGaps(frontier, gaps) {
			return fmt.Errorf("unsupported interior migration gap before %s: verify the original ledger before replaying %s", frontier, gaps[0])
		}
		var migration, table string
		var applied bool
		err = tx.QueryRow(ctx, migrationTables).Scan(&migration, &table, &applied)
		if err == nil {
			if !applied {
				return fmt.Errorf("unsupported application schema: unrecorded %s conflicts with existing %s", migration, table)
			}
			return fmt.Errorf("unsupported application schema: installed %s requires durable table %s", migration, table)
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if err := checkMigrationMarkers(ctx, tx, gaps); err != nil {
			return err
		}
		if !needsWorkflow {
			if err := checkInstalledVoidSettlement(ctx, tx); err != nil {
				return err
			}
		}
		if err := checkCommentOwnership(ctx, tx); err != nil {
			return err
		}
		// These columns already exist at 003. Reject the ambiguous designation
		// on the source before earlier pending steps (including settlement) can
		// commit. Migration 058 repeats the check at cutover.
		if legacyLocations {
			var ambiguous bool
			err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM locations WHERE object_type='customer' AND is_primary
				GROUP BY object_id HAVING count(*)>1)`).Scan(&ambiguous)
			if err != nil {
				return err
			}
			if ambiguous {
				return errors.New("Customer master preflight: duplicate Primary Locations; explicitly review the recorded designations before migration")
			}
		}
		if legacyItems {
			if err := checkLegacyItemFacets(ctx, tx); err != nil {
				return err
			}
		}
	}
	if !hasUsers {
		// A genuine empty or interrupted initializer may have only its ledger
		// and provenance checkpoint. Don't bootstrap over untracked data.
		var populated bool
		err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM pg_class c
			WHERE c.relnamespace=current_schema()::regnamespace AND c.relkind IN ('r','p','v','m','f','S')
			AND c.relname NOT IN ('schema_migrations','schema_initialization')
			AND NOT EXISTS(SELECT FROM pg_depend d WHERE c.relkind='S' AND d.classid='pg_class'::regclass
				AND d.objid=c.oid AND d.refclassid='pg_class'::regclass
				AND d.refobjid=to_regclass('schema_migrations') AND d.deptype IN ('a','i'))
			AND NOT EXISTS(SELECT FROM pg_depend d WHERE d.classid='pg_class'::regclass
				AND d.objid=c.oid AND d.deptype='e'))`).Scan(&populated)
		if err != nil {
			return err
		}
		if populated {
			return errors.New("unsupported application schema: untracked relations in an uninitialized installation")
		}
	} else if !hasLedger {
		return errors.New("unsupported application schema: users table exists without a migration ledger")
	}
	if !pending {
		return nil
	}
	if hasLedger {
		var canRecord bool
		if err := tx.QueryRow(ctx, `SELECT has_column_privilege('schema_migrations','name','INSERT')`).Scan(&canRecord); err != nil {
			return err
		}
		if !canRecord {
			return errors.New("pending migrations require INSERT privilege on the migration ledger")
		}
		var migration, routine string
		err = tx.QueryRow(ctx, migrationRoutines).Scan(&migration, &routine)
		if err == nil {
			return fmt.Errorf("pending %s requires ownership of application routine %s", migration, routine)
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
	}
	// DDL needs effective ownership, not merely table write grants. The
	// documented installation schema is application-only; extension members
	// are managed separately and are not altered by FreeFSM migrations.
	var ownsRelations, canCreateTemp bool
	err = tx.QueryRow(ctx, `SELECT NOT EXISTS (
		SELECT FROM pg_class c WHERE c.relnamespace=current_schema()::regnamespace
		AND c.relkind IN ('r','p','S') AND NOT pg_has_role(c.relowner,'USAGE')
		AND NOT EXISTS(SELECT FROM pg_depend d WHERE d.classid='pg_class'::regclass
			AND d.objid=c.oid AND d.deptype='e')
	),has_database_privilege(current_database(),'TEMP')`).Scan(&ownsRelations, &canCreateTemp)
	if err != nil {
		return err
	}
	if !ownsRelations {
		return errors.New("pending migrations require ownership of application tables and sequences; check the configured database role")
	}
	if needsWorkflow && !canCreateTemp {
		return errors.New("workflow migration requires TEMP privilege on the application database")
	}
	return nil
}

// These distinguish physical source shapes even when the migration did not
// introduce a table. Restore markers must also be absent on the list parent:
// replaying ALTER TABLE against unrecorded columns would fail after cutover.
func checkMigrationMarkers(ctx context.Context, tx pgx.Tx, gaps []string) error {
	var migration, marker string
	err := tx.QueryRow(ctx, `WITH typed_columns(m,relation,col,typ,required) AS (VALUES
			('012_smtp_settings','company_settings','smtp_host','text',true),
			('012_smtp_settings','company_settings','smtp_port','integer',true),
			('012_smtp_settings','company_settings','smtp_user','text',true),
			('012_smtp_settings','company_settings','smtp_password','text',true),
			('012_smtp_settings','company_settings','smtp_from','text',true),
			('126_list_state','list_states','company_id','bigint',true),
			('126_list_state','list_states','user_id','bigint',true),
			('126_list_state','list_states','list_key','text',true),
			('126_list_state','list_states','values_query','text',true),
			('126_list_state','list_states','revision','bigint',true),
			('126_online_execution_fence','online_save_actions','execution_token','uuid',false),
			('126_online_execution_fence','online_save_actions','execution_fenced','boolean',true),
			('127_restore_email_policy','online_save_actions','execution_review','text',false),
			('127_restore_email_policy','restore_email_policy_import','singleton','boolean',true),
			('127_restore_email_policy','restore_email_policy_import','complete','boolean',true),
			('127_restore_email_policy','restore_email_policy','singleton','boolean',true),
			('127_restore_email_policy','restore_email_policy','epoch','uuid',true),
			('127_restore_email_policy','restore_email_policy','enabled','boolean',true),
			('127_restore_email_policy','restore_email_policy','revision','bigint',true),
			('127_restore_email_policy','restore_email_policy','last_enable_operation','uuid',false),
			('128_operation_recovery_epoch','operation_admissions','observed_epoch','uuid',true)
	), markers(migration,marker,present) AS (
		VALUES
			('074_operational_activity','operational_field_activity()',to_regprocedure(format('%I.operational_field_activity()',current_schema())) IS NOT NULL),
			('075_job_title_whitespace','job_title_nonblank_guard()',to_regprocedure(format('%I.job_title_nonblank_guard()',current_schema())) IS NOT NULL)
		UNION ALL
		-- CREATE FUNCTION (not OR REPLACE) also conflicts with an unrecorded routine.
		SELECT '128_operation_recovery_epoch','operation_observation_epoch()',
			CASE WHEN count(*)=0 THEN false
				WHEN bool_and(prokind='f' AND NOT proretset AND prorettype='uuid'::regtype AND provolatile='s') THEN true END
		FROM pg_proc WHERE oid=to_regprocedure(format('%I.operation_observation_epoch()',current_schema()))
		UNION ALL
		SELECT m,relation||'.'||col,EXISTS(SELECT FROM pg_attribute
			WHERE attrelid=to_regclass(format('%I.%I',current_schema(),relation)) AND attname=col AND NOT attisdropped)
		FROM (VALUES ('075_file_transfer_scope','file_transfer_chunks','user_id'),
			('075_file_transfer_scope','file_transfer_chunks','session_hash')) AS columns(m,relation,col)
		UNION ALL
		SELECT m,relation||'.'||col,CASE WHEN attnum IS NULL THEN false
			WHEN atttypid=typ::regtype AND attnotnull=required
			-- First list saves omit revision and return its initial value.
			AND (relation <> 'list_states' OR col <> 'revision' OR EXISTS (
				SELECT FROM pg_attrdef WHERE adrelid=attrelid AND adnum=attnum
					AND pg_get_expr(adbin,adrelid) IN ('1','1::bigint','''1''::bigint')
			))
			-- Both save-action admission paths omit this NOT NULL flag.
			AND (col <> 'execution_fenced' OR EXISTS (
				SELECT FROM pg_attrdef WHERE adrelid=attrelid AND adnum=attnum
					AND pg_get_expr(adbin,adrelid)='false'
			))
			-- Admissions omit the epoch. Require a direct call bound to this
			-- schema's function, not a constant UUID or a same-named substitute.
			AND (col <> 'observed_epoch' OR EXISTS (
				SELECT FROM pg_attrdef d JOIN pg_depend dep
					ON dep.classid='pg_attrdef'::regclass AND dep.objid=d.oid
				WHERE d.adrelid=attrelid AND d.adnum=attnum
					AND dep.refclassid='pg_proc'::regclass
					AND dep.refobjid=to_regprocedure(format('%I.operation_observation_epoch()',current_schema()))
					AND pg_get_expr(d.adbin,d.adrelid)='operation_observation_epoch()'
			)) THEN true END
		FROM typed_columns LEFT JOIN pg_attribute
			ON attrelid=to_regclass(format('%I.%I',current_schema(),relation)) AND attname=col AND NOT attisdropped
		UNION ALL
		-- ON CONFLICT DO NOTHING needs immediate uniqueness across all rows.
		-- Key order and INCLUDE columns do not change the list identity.
		SELECT '126_list_state','list_states uniqueness',EXISTS (
			SELECT FROM pg_index i
			JOIN pg_attribute a ON a.attrelid=i.indrelid
				AND a.attnum IN (i.indkey[0],i.indkey[1],i.indkey[2])
			WHERE i.indrelid=to_regclass(format('%I.list_states',current_schema()))
				AND i.indisunique AND i.indisvalid AND i.indimmediate AND i.indpred IS NULL
				AND i.indnkeyatts=3 AND a.attname IN ('company_id','user_id','list_key')
			GROUP BY i.indexrelid HAVING count(*)=3
		) AND NOT EXISTS (
			-- Without a conflict target PostgreSQL checks every write-ready
			-- unique or exclusion index, even alongside an immediate identity.
			SELECT FROM pg_index i
			WHERE i.indrelid=to_regclass(format('%I.list_states',current_schema()))
				AND i.indisready AND (i.indisunique OR i.indisexclusion) AND NOT i.indimmediate
		)
		UNION ALL
		SELECT '126_online_execution_fence','online_execution_fence_identity',
			CASE WHEN count(*)=0 THEN false WHEN bool_and(contype='c' AND convalidated
				AND pg_get_expr(conbin,conrelid,true)='NOT execution_fenced OR execution_token IS NOT NULL') THEN true END
		FROM pg_constraint WHERE conrelid=to_regclass(format('%I.online_save_actions',current_schema()))
			AND conname='online_execution_fence_identity'
	)
	SELECT migration,marker FROM markers LEFT JOIN schema_migrations ON name=migration
	WHERE present IS NULL OR (name IS NOT NULL AND NOT present) OR (migration=ANY($1::text[]) AND present)
		OR (name IS NULL AND migration IN ('012_smtp_settings','126_online_execution_fence','127_restore_email_policy','128_operation_recovery_epoch') AND present)
	-- Report a missing routine before a malformed default that depends on it.
	ORDER BY migration,present NULLS LAST,marker LIMIT 1`, gaps).Scan(&migration, &marker)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return fmt.Errorf("unsupported application schema: migration ledger for %s disagrees with %s", migration, marker)
}

// 004 already has all source fields validated by 058_item_facets. Use the
// same PostgreSQL text/NUMERIC semantics without installing the 058 function
// or touching source sequences, rows or grants. 058 repeats this at cutover.
func checkLegacyItemFacets(ctx context.Context, tx pgx.Tx) error {
	var id int64
	err := tx.QueryRow(ctx, `SELECT id FROM items
		WHERE btrim(name)='' OR type NOT IN ('service','product')
		OR unit_price<0 OR unit_cost<0 OR unit_price::text IN ('NaN','Infinity','-Infinity')
		OR unit_cost::text IN ('NaN','Infinity','-Infinity') OR btrim(sku)<>sku
		OR NOT CASE WHEN tax_rate='' THEN true
			WHEN btrim(tax_rate) ~ '^([0-9]+([.][0-9]*)?|[.][0-9]+)[[:space:]]*%?$'
				AND pg_input_is_valid(btrim(replace(tax_rate,'%','')), 'numeric')
			THEN btrim(replace(tax_rate,'%',''))::numeric BETWEEN 0 AND 100
			ELSE false END ORDER BY id LIMIT 1`).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return fmt.Errorf("Item cutover requires explicit resolution of invalid name, type, price, cost, tax or ambiguous SKU: Item %d", id)
}
