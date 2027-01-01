package database

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/freefsm-project/freefsm/internal/testutil"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const taggedFileContent = "Service evidence from the original Estimate."

// The source rows are synthetic. Exercise the tagged schema's normal guards
// for a reverted cycle followed by a new conversion of the same Estimate.
func taggedConversionSource(t *testing.T) *DB {
	t.Helper()
	ctx := context.Background()
	db := workflowUpgradeFixture(t, "000_")
	const v070 = "4d0a97ee316753214410502e98f88613edbf7adc"
	source := testutil.HistoricalSettlementSource{MapFS: exactHistorySQL(t, v070)}
	if err := source.Install(ctx, db.Pool, db.Migrate); err != nil {
		t.Fatal(err)
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := db.Pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO users(company_id,email,password_hash,name,role)
		SELECT id,'operator@example.test','x','Operator','admin' FROM companies;
		INSERT INTO customers(company_id,display_name) SELECT id,'Customer' FROM companies;
		INSERT INTO estimates(company_id,customer_id,title,deleted_at)
		SELECT company_id,id,'Archived',now() FROM customers;
		INSERT INTO custom_field_definitions(company_id,object_type,name,field_type,conversion_key)
		SELECT id,'estimate','Service area','text','service-area' FROM companies
		UNION ALL SELECT id,'invoice','Work location','text','service-area' FROM companies;
		INSERT INTO estimates(company_id,customer_id,status_id,title,line_items,custom_fields)
		SELECT c.company_id,c.id,s.id,'Converted','[{"title":"Service","quantity":1,"unit_price":19.75}]',
			jsonb_build_array(jsonb_build_object('definition_id',d.id,'value','North wing'))
		FROM customers c JOIN statuses s USING(company_id)
		JOIN custom_field_definitions d USING(company_id)
		WHERE s.category_key='estimate:accepted' AND s.is_category_default
			AND d.object_type='estimate' AND d.conversion_key='service-area';
		UPDATE company_settings SET next_invoice_number=73001`)
	path := filepath.Join(t.TempDir(), "service.txt")
	if err := os.WriteFile(path, []byte(taggedFileContent), 0600); err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO files(company_id,object_type,object_id,original_name,stored_name,mime_type,file_size,file_path,uploaded_by)
		SELECT e.company_id,'estimate',e.id,'report.txt','service.txt','text/plain',$1,$2,u.id
		FROM estimates e JOIN users u USING(company_id) WHERE e.title='Converted'`, len(taggedFileContent), path)

	// v0.7.0 internal/conversion/conversion.go: mapCustomFields, logActivity and Result.
	const convert = `INSERT INTO invoices(company_id,customer_id,estimate_id,status_id,title,invoice_number,line_items,custom_fields)
		SELECT e.company_id,e.customer_id,e.id,s.id,e.title,cs.next_invoice_number,e.line_items,
			jsonb_build_array(jsonb_build_object('definition_id',dst.id,'value',e.custom_fields->0->'value'))
		FROM estimates e JOIN company_settings cs USING(company_id) JOIN statuses s USING(company_id)
		JOIN custom_field_definitions src ON src.company_id=e.company_id AND src.id=(e.custom_fields->0->>'definition_id')::bigint
		JOIN custom_field_definitions dst ON dst.company_id=e.company_id AND dst.object_type='invoice' AND dst.conversion_key=src.conversion_key
		WHERE e.title='Converted' AND s.category_key='invoice:draft' AND s.is_category_default;
		UPDATE company_settings SET next_invoice_number=next_invoice_number+1;
		INSERT INTO estimate_invoice_conversion_cycles
			(id,company_id,estimate_id,invoice_id,invoice_number,source_snapshot,converted_by)
			SELECT gen_random_uuid(),e.company_id,e.id,i.id,i.invoice_number,to_jsonb(e),u.id
			FROM estimates e JOIN invoices i ON i.estimate_id=e.id JOIN users u ON u.company_id=e.company_id
			WHERE i.conversion_hidden_at IS NULL;
		UPDATE estimates e SET conversion_hidden_at=c.converted_at
			FROM estimate_invoice_conversion_cycles c WHERE e.id=c.estimate_id AND c.reverted_at IS NULL;
		UPDATE files f SET object_type='invoice',object_id=c.invoice_id FROM estimate_invoice_conversion_cycles c
			WHERE f.object_type='estimate' AND f.object_id=c.estimate_id AND c.reverted_at IS NULL;`
	const receipt = `INSERT INTO activity_logs(company_id,actor_id,action,object_type,object_id,metadata)
		SELECT c.company_id,u.id,
			CASE WHEN c.reverted_at IS NULL THEN 'estimate_converted' ELSE 'invoice_conversion_reverted' END,
			CASE WHEN c.reverted_at IS NULL THEN 'estimate' ELSE 'invoice' END,
			CASE WHEN c.reverted_at IS NULL THEN c.estimate_id ELSE c.invoice_id END,
			jsonb_build_object('conversion_cycle_id',c.id,'estimate_id',c.estimate_id,'invoice_id',c.invoice_id,
				'direction',CASE WHEN c.reverted_at IS NULL THEN 'estimate_to_invoice' ELSE 'invoice_to_estimate' END,
				'actor_name',u.name,'entity_name',i.title)
		FROM estimate_invoice_conversion_cycles c JOIN invoices i ON i.id=c.invoice_id
		JOIN users u ON u.id=coalesce(c.reverted_by,c.converted_by)
		ORDER BY c.invoice_number DESC LIMIT 1;
		INSERT INTO estimate_invoice_conversion_operations
		(company_id,operation,idempotency_key,actor_id,request_fingerprint,result)
		SELECT c.company_id,CASE WHEN c.reverted_at IS NULL THEN 'convert' ELSE 'revert' END,
			gen_random_uuid(),coalesce(c.reverted_by,c.converted_by),'source-'||c.invoice_number,
			jsonb_build_object('cycle_id',c.id,'InvoiceID',c.invoice_id,'EstimateID',c.estimate_id,
				'InvoiceNumber',c.invoice_number,'Reverted',c.reverted_at IS NOT NULL,
				'SourceCustomFields',c.source_snapshot->'custom_fields','InvoiceCustomFields',i.custom_fields)
		FROM estimate_invoice_conversion_cycles c JOIN invoices i ON i.id=c.invoice_id
		ORDER BY c.invoice_number DESC LIMIT 1`
	exec(convert + receipt)
	exec(`SELECT set_config('freefsm.conversion_revert_cycle',id::text,true) FROM estimate_invoice_conversion_cycles;
		SELECT set_config('freefsm.status_transition','allowed',true);
		UPDATE estimate_invoice_conversion_cycles SET reverted_at=now(),reverted_by=(SELECT id FROM users);
		UPDATE invoices SET conversion_hidden_at=now();
		UPDATE estimates SET conversion_hidden_at=NULL,status_id=(SELECT id FROM statuses
			WHERE category_key='estimate:draft' AND is_category_default) WHERE title='Converted';
		UPDATE files f SET object_type='estimate',object_id=c.estimate_id
			FROM estimate_invoice_conversion_cycles c WHERE f.object_id=c.invoice_id;` + receipt)
	exec(`SELECT set_config('freefsm.status_transition','allowed',true);
		UPDATE estimates SET status_id=(SELECT id FROM statuses WHERE category_key='estimate:accepted'
			AND is_category_default) WHERE title='Converted';` + convert + receipt)
	return db
}

func taggedDocumentFacts(t *testing.T, db *DB) string {
	t.Helper()
	ctx := context.Background()
	var path string
	mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT f.file_path FROM files f
		JOIN invoices i ON f.object_type='invoice' AND f.object_id=i.id
		JOIN estimate_invoice_conversion_cycles c ON c.invoice_id=i.id
		JOIN estimate_invoice_conversion_cycles old ON old.estimate_id=c.estimate_id
		JOIN invoices prior ON prior.id=old.invoice_id
		WHERE i.invoice_number=73002 AND i.conversion_hidden_at IS NULL AND c.reverted_at IS NULL
		AND prior.invoice_number=73001 AND prior.conversion_hidden_at=old.reverted_at`), &path)
	if data, err := os.ReadFile(path); err != nil || string(data) != taggedFileContent {
		t.Fatalf("transferred File content missing or changed: %v", err)
	}
	var facts string
	mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT jsonb_build_object(
			'estimates',(SELECT jsonb_agg(jsonb_build_array(id,company_id,customer_id,status_id,title,line_items,custom_fields,deleted_at,conversion_hidden_at) ORDER BY id) FROM estimates),
			'invoices',(SELECT jsonb_agg(jsonb_build_array(id,company_id,customer_id,status_id,estimate_id,title,line_items,custom_fields,invoice_number,deleted_at,conversion_hidden_at) ORDER BY id) FROM invoices),
			'activity',(SELECT jsonb_agg(jsonb_build_array(id,company_id,actor_id,action,object_type,object_id,metadata,created_at) ORDER BY id)
				FROM activity_logs WHERE object_type IN ('estimate','invoice')),
			'pair',(SELECT jsonb_agg(jsonb_build_array(id,company_id,object_type,name,field_type,conversion_key) ORDER BY id)
				FROM custom_field_definitions WHERE conversion_key='service-area'),
			'next',(SELECT next_invoice_number FROM company_settings),
			'file',(SELECT jsonb_build_array(id,company_id,object_type,object_id,original_name,stored_name,mime_type,file_size,file_path,uploaded_by,created_at) FROM files),
			'cycles',(SELECT jsonb_agg(c ORDER BY invoice_number) FROM estimate_invoice_conversion_cycles c),
			'receipts',(SELECT jsonb_agg(o ORDER BY idempotency_key) FROM estimate_invoice_conversion_operations o)
		)::text`), &facts)
	return facts
}

func TestTaggedArchiveAndConversionUpgrade(t *testing.T) {
	ctx := context.Background()
	db := taggedConversionSource(t)
	var history, payloads bool
	mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT
		(SELECT array_agg(a.action ORDER BY a.id) FROM activity_logs a
			JOIN estimate_invoice_conversion_cycles cycle ON cycle.id::text=a.metadata->>'conversion_cycle_id'
			WHERE (a.object_type='estimate' AND a.object_id=cycle.estimate_id AND a.actor_id=cycle.converted_by)
			   OR (a.object_type='invoice' AND a.object_id=cycle.invoice_id AND a.actor_id=cycle.reverted_by))
			IS NOT DISTINCT FROM ARRAY['estimate_converted','invoice_conversion_reverted','estimate_converted'],
		count(*) FILTER (WHERE o.result->'SourceCustomFields'=c.source_snapshot->'custom_fields'
			AND o.result->'InvoiceCustomFields'=i.custom_fields
			AND i.custom_fields @> '[{"value":"North wing"}]'
			AND c.source_snapshot->'custom_fields' @> '[{"value":"North wing"}]'
			AND i.custom_fields<>c.source_snapshot->'custom_fields')=3
		FROM estimate_invoice_conversion_operations o
		JOIN estimate_invoice_conversion_cycles c ON c.id::text=o.result->>'cycle_id'
		JOIN invoices i ON i.id=c.invoice_id`), &history, &payloads)
	if !history || !payloads {
		t.Fatalf("incomplete tagged source: activity=%t, custom field receipts=%t", history, payloads)
	}
	before := taggedDocumentFacts(t, db)
	for run := 1; run <= 2; run++ {
		if err := db.CheckMigrationSource(ctx); err != nil {
			t.Fatal(err)
		}
		if err := db.Migrate(ctx, MigrationFS()); err != nil {
			t.Fatal(err)
		}
		if taggedDocumentFacts(t, db) != before {
			t.Fatalf("run %d changed retained documents, conversion provenance or result", run)
		}
		var reserved, retained bool
		mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT count(*)=3 AND count(*) FILTER (WHERE o.operation='revert')=1
			AND bool_and(a.operation_type='conversion.legacy'
			AND a.client_key='legacy.unknown' AND a.user_id IS NOT DISTINCT FROM o.actor_id),
			(SELECT sha256 IS NULL AND removed_at IS NULL FROM files) AND NOT EXISTS(SELECT FROM file_publications)
			FROM estimate_invoice_conversion_operations o
			JOIN operation_admissions a ON a.operation_id=o.idempotency_key`), &reserved, &retained)
		if !reserved {
			t.Fatalf("run %d lost the legacy operation binding", run)
		}
		if !retained {
			t.Fatalf("run %d removed the File or invented publication evidence", run)
		}
		for _, query := range []string{
			`UPDATE estimates SET notes='rewrite' WHERE title='Archived'`,
			`UPDATE estimates SET notes='rewrite' WHERE title='Converted'`,
			`UPDATE invoices SET notes='rewrite' WHERE invoice_number=73001`,
		} {
			_, err := db.Pool.Exec(ctx, query)
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.Code != "P0001" {
				t.Fatalf("run %d expected a document guard for %s, got %v", run, query, err)
			}
		}
	}
}

func TestTaggedAmbiguousLinkRefusal(t *testing.T) {
	ctx := context.Background()
	t.Setenv("FREEFSM_ASSET_ASSOCIATION_REVIEW_FILE", "")
	t.Setenv("FREEFSM_ASSET_REVIEW_FILE", "")
	db := taggedConversionSource(t)
	// Both Customers exist in the same company. The old schema permits this
	// reference but cannot establish when, or whether, the Asset moved.
	if _, err := db.Pool.Exec(ctx, `INSERT INTO assets(company_id,customer_id,asset_type_id,name)
		SELECT c.company_id,c.id,a.id,'Recorded Asset' FROM customers c JOIN asset_types a USING(company_id)
		WHERE a.name='Generator';
		INSERT INTO customers(company_id,display_name) SELECT id,'Other Customer' FROM companies;
		INSERT INTO jobs(company_id,customer_id,asset_id,job_type)
		SELECT c.company_id,c.id,a.id,'Historical service' FROM customers c JOIN assets a USING(company_id)
		WHERE c.id<>a.customer_id`); err != nil {
		t.Fatal(err)
	}
	review, err := db.AssetAssociationPreflight(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var ambiguous bool
	mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT $1::jsonb @>
		'[{"job_links":[{"cross_customer":true,"effective_date":null}]}]'`, review.Evidence), &ambiguous)
	if !ambiguous {
		t.Fatal("review inventory omitted the undated cross-Customer link")
	}

	// A refusal must preserve the whole installed source, not just the count
	// of committed migrations or a subset of business projections.
	capture := func() map[string]string {
		t.Helper()
		var names []string
		mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT array_agg(tablename::text)
			FROM pg_tables WHERE schemaname=current_schema()`), &names)
		rows := make(map[string]string, len(names))
		for _, name := range names {
			var data string
			mustMigrationScan(t, db.Pool.QueryRow(ctx, `SELECT coalesce(jsonb_agg(to_jsonb(r)
				ORDER BY to_jsonb(r)), '[]')::text FROM `+pgx.Identifier{name}.Sanitize()+` r`), &data)
			rows[name] = data
		}
		return rows
	}
	before := capture()
	sequences := testutil.Sequences(t, ctx, db.Pool)
	documents := taggedDocumentFacts(t, db)
	for run := 1; run <= 2; run++ {
		if err := db.CheckMigrationSource(ctx); err != nil {
			t.Fatal(err)
		}
		err := db.Migrate(ctx, MigrationFS())
		if err == nil || !strings.Contains(err.Error(), "FREEFSM_ASSET_ASSOCIATION_REVIEW_FILE") {
			t.Fatalf("run %d expected Asset association review refusal, got %v", run, err)
		}
		if !maps.Equal(before, capture()) || documents != taggedDocumentFacts(t, db) {
			t.Fatalf("run %d changed the installed source on refusal", run)
		}
		testutil.AssertSequenceUpgrade(t, ctx, db.Pool, sequences)
	}
}
