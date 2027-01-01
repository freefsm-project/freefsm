# Ownership, masters and Item facets — #111

**Contraction blocked.** Inventory at `28d2b88` plus the Comment and File preflights and Activity correction
below. Batch IDs are `internal/database/migrations/` filename stems (append
`.up.sql`); numeric prefixes repeat. These are implemented batches, not a
claim that an installation has applied them. Match the full names to the
installation's migration records and verify the data before switching readers.
Paths below are relative to `internal/` unless stated otherwise.

## Expand → migrate → verify

| Batch | Preserved fact and authoritative mapping | Block or retain |
|---|---|---|
| `016_comments`, `021_company_id_multitenant`, `025_files`, `043_estimate_invoice_conversion` | Keep IDs, typed parent, timestamps, `comments.author_id` and `files.uploaded_by`. 043 fills null relation companies from the sole company or matching typed parent; rejects unresolved company and conflicting document company. Conversion can change the parent, never the Own anchor. | Company evidence does not prove a human identity. Before upgrade check every author/uploader against the original User and company, and every typed target including archived/hidden rows. Unsupported types (including Item), orphan, mismatch or reused identity need reviewed source evidence; never assign the editor, remover, converter, current assignee or Administrator. |
| `058_comment_threads`, `087_comment_eligibility` | Preserve text and author. No prior reply/removal fact: leave null. Receipts bind intent; Job/Estimate/Invoice eligibility revisions are current baselines, not past lifecycle events. | `database/comment_ownership_preflight.go` validates typed parent, company, original author, same-parent thread root and any recorded `removed_by` User. Unknown remover stays unknown. 016 has no author FK. A matching name or an “Unknown” label cannot establish Own; missing previously deleted text cannot be recreated. |
| `047_file_ownership`, `058_file_publication`, `070_file_api_attribution`, `073_file_publication_client`, `075_file_transfer_scope`, `108_lease_collaboration` | 047 verifies same-company uploader and supported parent and guards both relationships; Lease support comes later. Preserve paths, stored/display names, size, MIME, bytes and removal evidence. Revision 1 is a baseline; unknown digest/occurrence stays null. 073 accepts only one matching successful upload audit with recorded web origin or API session ID. 075 copies chunk scope from its transfer FK. | A transfer is not a File. Unknown client stays unclaimable on replay; review, never bind the latest session. Reconcile `services/file_review.go` findings with durable storage; missing or conflicting bytes require recovery from a verified copy. Keep removed metadata and Delivery attachments (`096_delivery_attachments`) separate from live access. |
| `022_asset_types`, `023_asset_statuses`, `024_assets`, `073_asset_identity` | Retain ID, Type, optional descriptive Status, serial, Customer, Location and Job references. Run `cmd/freefsm-asset-preflight` from the repo root against `FREEFSM_ASSET_PREFLIGHT_DATABASE_URL`; supply `FREEFSM_ASSET_REVIEW_FILE` with current snapshot, reviewer, reason and one explicit unique Number and class per ID. Known Number/class must match. | No class from Customer FK, serial, Type, Status or Lease. Resolve conflicting Location/Customer or incomplete, stale or duplicate mappings first. `customer_owned` requires an owner; `company_owned` has optional placement and no Customer Location when unplaced. Preserve `asset_identity_migration_evidence`. |
| `076_asset_associations`, `077_asset_association_repairs`, `085_asset_service_entries`, `125_service_entry_batch_receipts` | Repeat inventory with `-associations`; `FREEFSM_ASSET_ASSOCIATION_REVIEW_FILE` needs matching snapshot, reviewer, reason, Administrator review and explicit retention of unknown dates. Store the observation in `asset_association_origins`, review in `asset_association_migration_evidence`. Derive periods from origin revisions and effective events. `jobs.asset_id` seeds `job_asset_links`; only matching company and Customer are operational. | Null origin start and legacy `linked_on` stay unknown. Cross-Customer links retain historical labels, not live access. No transfer from `created_at`, service from notes, or placement from coverage. Keep original links, events, corrections, revisions and receipts. Verify every old link against the new rows; later multiple links cannot round-trip through one slot. |
| `004_items`, `027_soft_delete`, `051_customer_company_backfill`, `058_item_facets`, `076_job_pricing`, `085_commercial_financial` | One ID: base name/type/description; Pricebook SKU/unit price/taxable/rate; Cost `unit_cost` independent. Preserve inactive and archived flags separately. 058 removes name uniqueness, seeds `item_sku_claims` for recorded nonempty SKUs including archived, and reserves later claims. Compare Job/Estimate/Invoice line snapshots and optional Item provenance, including hidden rows, independently of today's catalog. | Invalid names/types, negative/nonfinite amounts, ambiguous SKU or invalid tax require explicit correction, not defaulting. No guessing old released SKUs or matching free text by name. New selections require base + Pricebook, active and unarchived; no current-price rewrite or Cost copy. Inventory residual null company IDs: `item_boundary.go`, `item.go`, `item_catalog.go`, `item_selection.go` and `activity.go` in `authorization/` still accept companyless Items. Resolve ownership before tightening these readers together. |
| `002_customers`, `003_locations`, `021_company_id_multitenant`, `027_soft_delete`, `050_customer_child_company_backfill`, `051_customer_company_backfill`, `058_customer_masters`, `068_integration_identity_master_guards` | 050 fills null child company from known Customer; 051 fills eligible null roots with exactly one company and repeats child matching. Keep `account_type` individual/company (Individual/Organization), display name, IDs, recorded primary Location and duplicate people/addresses. No prior primary Contact: default false. Contact Customer and Location typed owner become immutable. | Run repo `cmd/freefsm-master-preflight`; review ambiguous kind, wrong-owner links, null/mismatched company and duplicate primaries. 058 blocks duplicate primary Locations; the report alone does not repair facts. Never merge, infer kind from company name, or create links from defaults. Retain legacy CRM `status`, `assigned_to`, `pipeline_status_id`, `lead_source_id` as data, not lifecycle or grants. |
| `074_job_planning`, `103_master_lease_dependencies`, `104_lease_placement_timeline`, `112_retained_lease_placement_timeline` | `jobs.customer_contact_id` seeds `job_contacts`; retain historical selections and `deleted_at` as archive evidence, distinct from conversion hiding. Validate unfinished work, commercial, placement and Lease dependencies. Customer cascade covers reviewed Contacts, Locations and Customer-owned Assets only; independent grants per affected type. | Unknown Lease store needs review. Preserve archived rows, old inconsistencies and history for explicit repair; no invented archive actor/time, inferred completion, automatic primary replacement or child revival. Customer restore restores only the Customer. |

### 042 ownership boundary

`database/database.go` locks `companies` first, then the 25 application tables
with `company_id` through 041 in name order. The inventory includes the 18
tables altered by 021 plus `asset_types`, `asset_statuses`, `assets`, `files`,
`activity_logs` (022–026), `dashboard_layouts` (034) and `invitation_tokens`
(040). Only these 25 participate in null counts, fills and verification.
An unrelated table with the same column cannot supply an ownership conflict.
Qualified `ONLY` operations exclude inherited rows. A missing, shadowed,
extension-owned or unsupported expected table blocks 042; check the installed
schema and migration connection's search path before retrying.

**2027-01-01 · `3d8672b`:** All three [legacy tenancy tests](../../internal/database/legacy_tenancy_test.go)
passed in the [host suite](acceptance.md). `TestLegacyTenantTablesMatchThrough041`
compared the list to embedded DDL offline. On disposable PostgreSQL 18.3
pre-042 schemas, `TestLegacyTenancyExcludesPrivateTables` covered private
tables, inheritance and multiple companies; `TestLegacyTenancyRejectsShadowTables`
covered temporary shadows of `companies` and `items`.

### Asset review snapshots

**Phase 3 working changes.** The association snapshot now binds company IDs.
Regenerate the inventory and review any pending association decisions again
against the new snapshot. Keep the association decision separate from the
Asset identity review of numbers and ownership. Verify each Job link and
placement against recorded company and Customer facts. Preserve unknown
dates explicitly; neither an identity decision nor a matching name proves
a relationship, a transfer or an effective date.

### Comment preflight and remediation

The original handler at `badcb0da45e79a14e08161e5b90ef3907f1fed51`
(`handlers/comments.go`, `router.go`) passed the signed-in User ID for
Customer, Project, Job, Estimate and Invoice. The v0.7.0 router also supports
Asset. The migration check uses the installed schema, including native Lease
IDs only after `105_draft_lease_registration`. Neither a matching ID in
another table nor a Lease dependency projection establishes a parent.

`DB.CheckMigrationSource` and `DB.Migrate` both run the read-only check before
migration writes, including on a current ledger. It accepts recorded inactive
authors, removed roots with replies, and archived or conversion-hidden targets.
Before 021 it checks identities without requiring nonexistent company columns.
After 021 it distinguishes conflicts from pending deterministic company backfills
(`042_normalized_invoice_settlement`, 043, 050/051). On a post-042 source,
043 requires a recorded company on Estimate/Invoice parents even with one
company. With multiple companies a null Comment company also requires an
already-owned parent. Future 050/051 Customer backfills cannot satisfy 043.
No company rule supplies an author. The check does not infer missing events or detect a historically
reused ID when all surviving references agree.

042 locks companies and tenant tables and rechecks ownership before materializing tenancy.
043 and `058_comment_threads` each lock companies, Comments, Users and parent tables
in the same order, then recheck ownership before relation backfill or thread creation.
Refusal rolls back that migration and leaves its starting ledger unchanged.
`DB.Migrate` rechecks before startup. Failure blocks startup and preserves earlier commits.

If blocked, keep writers stopped. Use the reported Comment ID to compare
`author_id`, `object_type`, `object_id` and, when present, `company_id` and
`reply_to` and `removed_by` against the verified original database, audit and backup. Restore
or explicitly reconcile only proven facts under operator review and rerun
preflight; it reports the first failing ID, never text, names or untrusted
type values. If the original identity or target cannot be established, keep
the source intact and block cutover. No automatic remap, delete or grant.

### File preflight and remediation

**2027-01-01 · `3d8672b`:** The [host suite](acceptance.md) passed all seven
`TestFileOwnership*` roots in [file_ownership_preflight_test.go](../../internal/database/file_ownership_preflight_test.go).
`TestFileOwnershipInstalledSchema` used a query stub. Six PostgreSQL 18.3
fixtures covered pre-settlement refusal, legacy tenancy, 043 backfill,
conversion-hidden documents, recorded removers and Lease parents.
`TestFileOwnershipRecordedRemover` rejected missing and cross-company
removers without changing the captured ledger, Files, companies or Invoice
evidence. Migration retained the original uploader, a distinct inactive
same-company remover and the recorded removal.

`database/file_ownership_preflight.go` checks installed Files from `025_files`
onward. `DB.CheckMigrationSource` and `DB.Migrate` inspect the source before
migration writes, including on a current ledger. This catches conflicts that
047 could otherwise report only after 042 had replaced inline Invoice payments.
The runner repeats the check under locks before 042 and 043 backfill ownership
and again before admission. A later refusal leaves earlier commits in place.

* Match `uploaded_by` to a User and `(object_type, object_id)` to a Customer,
  Project, Job, Asset, Estimate or Invoice in the File's company. Lease support
  starts at `108_lease_collaboration`. Include removed Files, inactive Users,
  archived parents and conversion-hidden documents. An Item or a matching ID
  under another type cannot satisfy 047.
* Pending 042 can fill null companies from the sole company or create a legacy
  company when none exists and all three references lack company IDs. Multiple
  companies with missing ownership block 042. After 042, pending 043 can fill
  only the File's missing company from the sole company or exact typed parent.
  The uploader and parent must already have ownership; 050/051 come too late.
* `058_file_publication` pairs `removed_at` with `removed_by` but has no
  remover foreign key. A recorded remover must resolve to a User in the File's
  company. A different or inactive User is valid. Leave absent removal history
  absent; the uploader remains the Own anchor.

On refusal, stop writers and workers. Use the first reported File ID and
reason to compare the company, typed parent, uploader and any removal pair
against the verified original database, audit records and matching backup.
Preserve the source. Restore or reconcile only proven facts under operator
review, then rerun preflight. Never clear a conflicting removal, substitute
an Administrator or delete the File to pass. Keep cutover blocked if evidence
is insufficient. Matching IDs cannot rule out historical ID reuse. Check bytes,
digests, transfer and publication receipts and client attribution separately.

## Consumer register

| Domain | Browser and authenticated HTTP | Field API and synchronization | Worker, report, export and history |
|---|---|---|---|
| Comment | `templates/comments_widget.templ` → `handlers/comments.go` → `authorization/comments.go` (`SubmitComment`, `RetainedComment`). Removed text needs audit and parent access. | `api/v1/comments.go`, `operation_batches.go`, `authorization/job_sync_model.go`: original parent, thread and author; no following conversion for offline intent. | No standalone Comment report or export in `exports/catalog.go`. `authorization/activity.go`, `exports/activity.go` and protected audit consume evidence, not ordinary removed text. `services/comment.go` still has physical `Delete`; no production constructor caller found. Keep it off routes. |
| File | `templates/files.templ`, `handlers/files.go`, `services/file*.go`, `authorization/files.go`: parent authority plus independent actions, uploader distinct from rename/removal actor. | `api/v1/files.go`, `file_transfer_request.go`, `authorization/file_sync.go`, `job_sync_model.go`: scoped chunks, publication and mutation receipts. | `delivery/` sends frozen attachments, not renamed live files. Activity/audit metadata follows parent access; no standalone File report/CSV. Conversion/reversion in `conversion/` and Delivery history remain consumers. |
| Asset | `templates/assets_*.templ`, `handlers/assets.go`, `asset_associations.go`, `job_assets.go`, `authorization/asset_associations.go`, `job_assets.go`, `job_master_context.go`. | `api/v1/jobs.go`, `service_entries.go`, `authorization/job_sync_model.go`, `service_entries.go`: operational context and bounded service history only, no field master updates. | `authorization/lease_billing_worker.go`, `lease_report.go`, `lease_coverage_timeline.go`, `exports/assets.go`, `authorization/lease_exports.go`, `activity.go`: placement, coverage and service history are distinct. Assigned activity and CSV download now check current operational links, not the single slot. |
| Item | `templates/items_*.templ`, `line_item_editor.templ`, `handlers/items.go`, `services/item.go`, `authorization/item_boundary.go`, `item.go`. Search and inline creation also consume facets. | `api/v1/items.go`, `authorization/item_catalog.go` (`SyncItems`), `item_selection.go`, `api/v1/commercial.go` and `job_pricing.go`: lookup/selection, no field Cost or maintenance. | `exports/items.go` separates base/Pricebook/Cost. `authorization/activity.go` filters history. Financial reports, PDF and Delivery consume captured commercial values, not a live Cost join. `track_inventory` and `is_active` still have form/save consumers; neither is an archive timestamp. |
| Customer, Contact, Location and archive | `templates/customers_*.templ`, `customer_children.templ`, `customer_archive.templ`, `handlers/customers.go`, `customer_children.go`, `authorization/customer_search.go`, `customer_archive*.go`, `master_restore.go`. | `api/v1/jobs.go`, `authorization/job_master_context.go`, `job_sync_model.go`: assigned first links only; no master archive/restore endpoint in field scope. | `delivery/` handoff and cancellation, Lease billing, `handlers/work_reports.go`, `financial_reports.go`, `lease_report.go`, `exports/customers.go`, `master_records.go`, `authorization/activity_lifecycle.go`: keep historical references and recheck current access. |

**All rows:** `exports/catalog.go` registers asynchronous CSV consumers;
`backup/backup.go` (`capture`, `restore`, `Recover`), `backup/database.go`
(`dump`, `validatePayload`) and `backup/storage.go` (`verifyFilesAt`) consume
the entire schema, sequences and durable files. Compare identities, typed
links, snapshots, audit/receipt rows, archive/hidden flags and bytes after
restart and recovery, including pending transfers. Restore a matching prior
binary and verified database/files together for rollback; no down migration
or mixed-version writers.

**Phase 2 Job links (5ac2da6 plus working edits).** At `5ac2da6`,
`handlers/jobs.go` checked Contact membership, but a selectable Asset could
appear current on both Edit and Relationships from the scalar alone.
Edit now uses `authorization/field_job_links.go` for both selections:
require current membership, matching owner, active target and visibility.
`authorization/job_links.go` also requires a matching operational Asset link
with `unlinked_at IS NULL` before selecting an existing Asset; it retains the historical
slot when that check fails. `handlers/job_contacts.go` treats `retain` as
omission. `authorization/{job_contacts,job_assets}.go` still own explicit
membership changes and historical Asset labels. `job_master_context.go` and
`job_sync_model.go` project authorized context; a stale Contact slot contributes
NULL to sync. Keep the single selections and mirror triggers. Check
`TestJobEditorsRetainHistoricalAssetSlotHTTP` alongside
`TestJobPlanningPreservesScalarOnlyContactHTTP` and
`TestJobEditorsRespectMasterScopeHTTP`.

**Remaining compatibility readers/writers:** `authorization/job_links.go`,
`job_planning.go`, `pdf_versions.go`, `handlers/jobs.go`, `invoices.go`,
`services/job.go`, `dependency.go`, `activity_resolver.go` and the SQL
mirrors still reference single selections. A retained slot is not evidence
of current authority. Prove replacement or unreachability per path before
retiring it. No zero-consumer or full interrupted-upgrade claim here.

## Evidence to reproduce

Unless a result is cited, these references describe test coverage only.
Prefix fixtures use the repository migration tree and do not establish
execution of a published historical binary.

* [File preflight results](#file-preflight-and-remediation): all seven host
  tests passed, including `TestFileOwnershipRecordedRemover`.
* `database/file_ownership_migration_integration_test.go` and
  `file_publication_migration_integration_test.go` start through 046;
  `file_publication_client_migration_integration_test.go` checks attribution.
  `handlers/offline_files_upgrade_test.go` uses pre-082 receipts.
  `handlers/comment_eligibility_upgrade_test.go` loads the installed tree at
  `24146beb22308c7f2a5107e53f708ded58b99842` (pre-087).
  `database/comment_ownership_preflight_test.go` uses original 016 SQL
  (with a pre-009 document), pre-042/pre-043 prefixes, v0.7.0 archived
  and converted documents and current Asset/Lease threads. It compares
  ledger and Comment rows on refusal, exercises read-only source inspection,
  races an uncommitted writer at 042, 043 and 058, and rechecks retained
  documents on rerun.
  `TestCommentOwnershipRefusalAcrossRestarts` in `cmd/freefsm` repeats
  `-migrate` and startup on one pre-125 installation with a cross-company
  Comment author. It checks redacted refusal, closed admission, no export
  worker updates and unchanged Comment, parent, installed facts and ledger.
  See `handlers/comments_v1_integration_test.go`
  and `file_publication_integration_test.go` for browser, denial and races.
* `database/asset_identity_migration_test.go` and
  `asset_association_migration_test.go` start through 045, exercise missing
  review and retained references, including the pre-077 repair boundary.
  `handlers/asset_restart_test.go`, `asset_association_repairs_test.go` and
  `TestActivityServiceEntryHistoryRequiresCurrentOperationalAssetHTTP` cover
  restart, multiple links and activity/export access.
* `database/item_upgrade_integration_test.go` and
  `customer_master_preflight_integration_test.go` use pre-058 rows, including
  archived Item 4301 with captured Job price, duplicate Contacts 702/703
  and duplicate primary Locations 704/705. See `handlers/item_permissions_integration_test.go`
  for facet, browser/API and selection races.
* `handlers/master_dependencies_upgrade_test.go` exercises pre-103 link
  discrepancies and unknown Lease storage; `customer_cascade_browser_test.go`,
  `customer_cascade_races_test.go`, `master_archive_backup_test.go` and
  `backup/files_roundtrip_integration_test.go` are targeted evidence, not a
  combined pre-v1 native rollback drill.
