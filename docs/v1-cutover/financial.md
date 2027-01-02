# Financial cutover ledger — #111

Baseline `28d2b88`; #18 FIN-01–04, COM-01–06, CFG-02, COL-04, AUTH-01–05,
API-01/02/06, OPS-03 and TEST-01–03. ADR 0003 supersedes the conversion
capability in 0002 and refines 0001; 0004 governs Delivery evidence.
See [acceptance](acceptance.md) for candidate scope and open gates. “Installed” means the
named batch exists in the candidate, not that an operator has run or verified
it. Match full `schema_migrations.name` against `internal/database/migrations/`
(`.up.sql` omitted); equal numeric prefixes are independent. Paths below are
relative to `internal/` unless stated otherwise.

## Expand → migrate → contract

| Installed batches | Source, mapping and remaining authority |
| --- | --- |
| `007_invoices_estimates`, `009_shared_doc_seq`, `027_soft_delete`, `034_invoice_numbers`, `060_document_number_identity`, `076_commercial_revision` | Keep separate document IDs, Customer/Job links, archive time and number sequences. 034 fills a missing Invoice number from its existing ID. 060 adds `number_label`, Estimate `document_number`, `issued_document_numbers` and high-water guards. Empty installed labels require authorized review before further issue; never derive the historical prefix from today's settings. 076 advances future counters, including retained documents; revision 1 is a baseline, not a history. Never renumber on restore/revert or reuse a hidden number. |
| `059_document_terms`, `061_customer_document_defaults`, `063_estimate_valid_through`, `065_optional_due_default`, `066_document_terms_initialization`, `077_commercial_anchors`, `078_commercial_operations`, `085_commercial_financial` | Keep recorded dates, offsets, lines, Item provenance and tax; NULL old terms mean unrecorded. Initialization/defaults apply to new records. Resolve missing titles/Customers or incompatible anchors explicitly. Empty `financial` selects recorded legacy arithmetic; nonempty accepted arithmetic governs that document, with decimal tax text and downgrade guards. No repricing from current Items, exemption, tax or defaults. `services/commercial_financial.go`, `commercial_api.go` and `authorization/commercial_operations.go` retain the historical decoder and v0 intent comparison for installed receipts; v1 intent for new operations. Keep until every dependent document, cycle, PDF and receipt is accounted for. |
| `042_normalized_invoice_settlement`, `090_retained_payment_provenance` | Strict maintenance cutover below. `invoices.payments` is dropped within 042, never a runtime fallback. Only immutable relational originals and compensating reversals determine money; `settlement_state` is a projection. Keep `settlement_legacy_evidence` (source JSON, review issues, capture time) as evidence only. Already-applied 042 is skipped; 090 adds missing nullable provenance/evidence storage without replay or reconstruction. Absence of an evidence row does not certify provenance. |
| `005_status_workflows`, `032_invoice_invoiced_status`, `044_category_status_workflows`, `058_workflow_evidence`, `058_workflow_reference_integrity`, `058_workflow_replacement`, `058_workflow_revisions`, `101_invoice_archive_effective_status`, `102_commercial_archive_readonly` | Installed labels and mutable monetary selections → reviewed **manual** slot by status ID. 044 seeds missing slots and consolidates duplicates, including archived/hidden references. Keep original reference inventory/mapping in `workflow_migration_evidence` where captured; no invented transitions. Keep `status_workflows` while joins/FKs depend on it. 101 protects zero-total Draft archive; 102 fences indirect archived edits. |
| `082_operation_admission`, `087_bounded_payment_operations`, `088_payment_method_labels`, `089_installed_payment_operations`, `091_payment_label_revisions`, `092_customer_payment_receipts`, `093_application_reversal_metadata` | Retain `settlement_idempotency` results/fingerprints, reserve recorded UUIDs in `operation_admissions`, preserve original bindings and reject ambiguous cross-family reuse. `bounded_payment_operations` records new outcomes. Method IDs stay fixed; label, Other description, channel and reversal metadata absent at capture remain unknown. 092 permits NULL Invoice for Customer receipts, not a new Payment table. No historical client, allocation, Credit, receipt or command synthesized. |
| `043_estimate_invoice_conversion`, `058_typed_custom_fields`, `072_historical_field_review`, `073_retained_global_fields`, `094_conversion_operation_admission` | Retain `invoices.estimate_id` as a link, never proof of a Conversion Cycle. 043 checks relation ownership and creates tombstones, `estimate_invoice_conversion_cycles` and `estimate_invoice_conversion_operations`. 044 removes `estimate_convertible` and `document_role`: any active Estimate is eligible subject to grants. Preserve cycle IDs, source snapshot, actor/times, events, pairings, document numbers and original command receipts. 094 reserves installed UUIDs, not an inferred client/revision/intent. No cycles backfilled from links, names or activity. |
| `062_document_pdf_versions`, `067_delivery_pdf_selection`, `095_pdf_source_review`, `096_pdf_source_identity` | Keep older saved PDF Files and frozen outbox PDFs as recorded; neither proves a generated version or selected ID. Immutable `document_pdf_versions` holds source snapshot/token, bytes, filename, generator and time. `pdf_operations`, presentation and source clocks guard new requests; missing clocks are baseline, not proof of old edits. Retain known historical source shapes; require review for unknown/stale evidence, never regenerate on download. |
| `045_document_delivery_outbox`, `058_mail_sender_snapshot`, `069_delivery_workflow_intent`, `096_delivery_attachments`, `097_delivery_dispatch_fence`, `098_delivery_commercial_intent`, `099_delivery_attempt_evidence`, `100_delivery_retry_receipts` | Preserve `document_deliveries`, `document_delivery_events` and `delivery_operations`: exact payload/PDF, recipients, attachments, sender, message ID, attempts, acceptance/provider evidence, opens and retry identity where recorded. Missing sender, extras, composition, expected revisions, handoff boundary, attempt correlation or original budget stay unknown. 097 records a **current** cancellation for unavailable pending work, not retrospective proof of no handoff. Unknown in-flight attempts need lease recovery. Never substitute current settings/content, revive cancelled work, infer Delivered from SMTP or advance workflow from missing intent. |

## Maintenance window and blocking checks

1. Stop old binaries, writers, API/sync, export and Lease workers and mail;
   drain in-flight work. Preserve a verified, matched prior DB and file-store
   backup with prior binary/configuration. Inventory ledger gaps using
   `database/migration_source.go` and `migration_histories.txt`. Resolve
   incompatible source, tenancy, numbering, relation and workflow findings
   **before** running the upgrade. Use `-workflow-preflight` and a reviewed
   `FREEFSM_WORKFLOW_MAPPING_FILE` bound to the frozen snapshot; include all
   archived and conversion-hidden references. Never run 042 alone as SQL.
2. For every installed Invoice reconcile actual payments, total, ownership
   and manual slot. A legacy “Paid” label proves neither a receipt nor a prior
   Sent transition. `database/workflow_preflight.go` accepts only Draft,
   Invoiced, Sent or Void for Invoice mappings; `database/database.go` carries
   review through 042 so its unreviewed label rewrite is not authority for
   an installed reviewed upgrade. Missing status remains unknown, not Draft.
   If records sharing one old ID require different manual slots, or evidence
   is insufficient, stop for explicit record-level resolution.
3. **Reviewed Void gate:** `database/checkReviewedVoidSettlement` (in
   `workflow_preflight.go`) checks every reference before applying pending
   migrations and again under the 042/044 Invoice locks. The 042 recheck
   follows the existing Companies-first tenancy lock order; failure rolls
   back tenancy changes in the same transaction. A reviewed
   `invoice:void` with nonempty legacy payments or an unreversed Payment or
   Credit application blocks startup and explicit migration. Correct the
   mapping from evidence or reconcile through supported financial operations,
   then repeat review. Fully reversed history alone does not block Void.
   The independent literal Void refusal in 042 remains; 043 also requires
   exactly one literal Draft per document workflow.
4. Run the application migrator (`-migrate` or startup) under maintenance.
   `materializeLegacyTenancy` and `preflightSettlement` stage per-Invoice
   totals and ordinal payments in the 042 transaction. While 042 is pending,
   source inspection and direct migration reject any visible relation named
   `settlement_migration_invoice_totals` or `settlement_migration_payments`.
   Both staging tables are created and dropped within that transaction;
   rollback removes new staging tables. Preserve any existing relation and
   verify ownership and contents before resolving the conflict and retrying.
   Never truncate or drop it as retry cleanup. Reject ambiguous
   company/Customer, invalid amounts, dates/timezone, methods, duplicate
   identities, mismatched actors and unsupported data. Preserve recorded
   UUIDs; otherwise use deterministic Invoice/ordinal keys with original
   receipt ID/source retained. Unknown actor, entry time and receipt ID stay
   unknown. Allocate by received date then array ordinal up to remaining due;
   excess alone creates source Credit. Staging is removed with the JSON
   column. No dual reader, dual writer or background reconciliation period.

   For pending 042, `invoices.payments` must be an array of objects with
   exact, case-sensitive keys. Require `amount` (positive JSON number in
   major units, exactly representable in cents), `method` (`cash`, `check`,
   `credit_card`, `transfer` or `other`) and `date` (valid `YYYY-MM-DD`
   calendar date with a nonzero year).
   Optional `id`, `reference` and `notes` must be strings. `actor_id` is a
   JSON integer and `created_at` an RFC 3339 string; either may be absent or
   null independently. Entry times require a nonzero year and `Z` or an
   offset within ±15:59. Fractional seconds use a decimal point; only zeros
   may follow the sixth digit so PostgreSQL preserves the exact instant.
   Invalid dates and times block staging without echoing their values.
   Unknown keys, case variants, duplicate keys visible
   to the decoder and quoted amounts block migration. PostgreSQL JSONB
   already collapses identical keys before preflight. Evidence retains the
   stored JSONB object, including explicit nulls.

   For **pending 042 only**, `database/settlement_reconciliation.go` derives
   expected records from the locked Invoices and canonical staging rows before
   SQL drops them. It checks every Invoice's identity, ownership, archive time
   and projection, and each Payment's identity, terms, nullable provenance,
   source JSONB, review issues, capture time, allocation and source Credit.
   Cumulative receipts in date/ordinal order determine the excess on each
   receipt independently. No applications, refunds or reversals should exist.
   PostgreSQL sorts SHA-256 row hashes; Go streams them into a transaction-local
   fingerprint on each side. A discrepancy after deferred constraints fire
   rolls back the entire 042 checkpoint. Preserve the source and investigate
   before retrying. This check cannot certify an already-installed 042 or
   replace the broader before/after comparison below.

5. Before admission compare identity sets and values, not just counts:
   each `invoice_payments` amount = `payment_invoice_allocations` +
   `customer_credits.original_amount_cents` (absent component zero).
   For each live source, original = available + live `credit_applications`
   + live `credit_refund_allocations`; each refund's allocations sum to
   `credit_refunds.amount_cents`. Exclude effects reversed by
   `settlement_reversals` without dropping originals. Reconcile each Invoice
   against live allocations + applications, never gross receipts. Check
   cycle/owner links, numbers, archived/hidden contents, files and PDF hashes,
   outbox/attempt identity, audit, command results and grants against source.
6. Transactions checkpoint **per migration**. A later failure can leave
   042 committed. Keep service closed, preserve evidence, re-inventory and
   resume only from verified checkpoints; never rerun 042 by deleting ledger
   entries. Roll back with prior binary and matching prior DB/files, not
   down SQL, mixed versions or a selective financial restore.

### Already installed 044: admission blocked on active effects

`database/migration_source.go` calls `checkInstalledVoidSettlement` in
the read-only source transaction after ledger and schema checks, before the
no-pending-migrations return. Startup and `-migrate` share that gate.
`DB.Migrate` repeats the check for an already-applied 044 in the candidate
chain before applying pending files. Only the stored manual slot and live
effects count; a zero-total projection or fully reversed history alone is
safe. The equivalent read-only inventory includes archived and hidden rows:

```sql
SELECT count(*) AS conflicting_invoices
FROM invoices i JOIN statuses s ON s.id = i.status_id
WHERE s.category_key = 'invoice:void' AND i.id IN (
  SELECT p.invoice_id FROM invoice_payments p WHERE p.invoice_id IS NOT NULL
  AND NOT EXISTS (SELECT FROM settlement_reversals r
                  WHERE r.operation_type='payment' AND r.operation_id=p.id)
  UNION ALL
  SELECT a.invoice_id FROM credit_applications a
  WHERE NOT EXISTS (SELECT FROM settlement_reversals r
                    WHERE r.operation_type='credit_application' AND r.operation_id=a.id)
);
```

If nonzero, admission and upgrade stop for evidence review and an approved remediation.
`statusflow/statusflow.go` rejects manual changes during active settlement;
`settlement.lockInvoice` refuses Void even for reversal. Do not rewrite the
slot, remove money, fabricate an unwind or replay 044. No automatic
post-044 repair is included.

## Consumer trace and retirement conditions

### Registered routes and direct callers (2027-01-01 revision, AC5)

Source scope: Go files under `internal/` and `cmd/`, excluding `scripts/`.
The [authenticated router](../../internal/handlers/router.go) runs
`bindAuthorization(authority)` after session authentication.
[`authorization.WithActor`](../../internal/handlers/authorization.go)
binds the service and actor before these handlers run:

* `CustomerHandler.Delete` returns on both failure and success of
  `ArchiveCustomer`. Only an unbound call continues to `CustomerSettlement`.
  Its other non-test caller, `CustomerAvailableCredit` in `settlement/query.go`, has
  no callers in scope. Only `handlers/settlement_test.go` calls
  `customerFinancialSummary`, which reads `InvoiceSettlement`.
* Invoice and Estimate download, preview and save return when
  [documentPDFVersions](../../internal/handlers/pdf_versions.go) handles the
  request; email does likewise for
  [selectedPDFEmail](../../internal/handlers/selected_pdf_email.go). Both
  return false **only** when `authorization.FromContext` finds no request.
  Denial cannot fall through to legacy rendering. The three calls to
  `invoicePDFDocument` with empty input (download, save, email) and its
  direct `InvoiceSettlement` read are behind those branches.
* `POST /invoices/{id}/payments` invokes `InvoiceHandler.RecordPayment` →
  `RecordBoundedPayment`, which rejects a missing or mismatched actor before
  `AcceptBoundedPayment`. The revised service and handler interface no longer
  expose the old direct `RecordPayment`. `cmd/freefsm/testdata/v070_payment.go`
  targets the historical v0.7.0 API.

The earlier `3d8672b` [configured host run](consumers.md#recorded-scope) passed
`TestNavigationDetailIndependentSettlementHTTP`,
`TestPDFArchiveIndependentGrantsAndExactSelectionHTTP` and
`TestBoundedPaymentIndependentAssignedGrantHTTP`. These support the routed
grant checks. At that revision direct calls still trusted `Actor.Role`.

The revised [settlement service](../../internal/settlement/settlement.go)
removed `Actor.Role` and `settlement.authorize`. Bounded Payment, application,
refund and reversal wrappers require a matching bound user and database pool.
The [direct readers](../../internal/settlement/query.go) delegate to
`GrantedInvoiceSettlement` and `CustomerMasterSettlement`. Historical writes
and unrestricted fixture reads moved to
[NewHistoricalFixture](../../internal/settlement/historical_fixture.go),
which requires a Go test binary. The fixture rejects bound requests and
does not implement the handler interface.

In the revised host suite `closure-suite-002`,
`TestSettlementRequiresBoundActor` denied absent and mismatched actors and
`TestHistoricalSettlementFixtureRejectsBoundRequests` denied a bound read
and write. `TestDirectSettlementRechecksRevokedFacetsAndRefund` first allowed
both reads and a refund. After grant removal the same bound context retained
parent access but both reads and refund requests with existing and new keys
were denied. Exactly one refund remained.

### Detail and reporting readers

* `handlers/invoices.go` (`Show`) requests `GrantedInvoiceSettlement` only
  for the settlement facet. `settlement/query.go` checks the bound actor and
  company and calls `authorization/parent_facets.go` for `settlement.view`.
  Customer detail obtains `CustomerCreditTotal` separately; the history
  reader `CustomerMasterSettlement` requires both All Records Credit and
  Settlement View plus Customer access. `CustomerHandler.Delete` returns
  through `ArchiveCustomer` when bound.
* `services/dashboard_stats.go` (`dashboardReceivables`) selects manual
  Invoiced/Sent, subtracts live allocations and applications from
  `FinancialTotals` and retains positive balances. `authorization/customer_receivables.go`
  excludes manual Draft/Void and returns scoped inputs. These are separate
  from the effective status display in `services/dashboard_drilldown.go`
  and the Invoice PDF source in `authorization/pdf_versions.go`.
* See [Invoice Assets](invoice-assets.md) and [Items](items.md) for the new
  selection regression case and Item maintenance lock. Recheck
  `TestCommercialFinancialHTTPPDFSettlementAgreement` alongside those cases.

### Prior consumer inventory

* **Browser and authenticated requests:** `handlers/{invoices,estimates,customers,
  settlement,office_payment,credit_applications,refunds,payment_methods}.go`,
  corresponding `templates/` views and `cmd/freefsm/static/js/` payment and
  Credit forms. `statusflow/statusflow.go`, `statusflow/invoice/rules.go` and
  SQL `invoice_effective_status` distinguish manual `status_id` from display:
  Void first, Draft without active effect, active partial, Paid with active
  effect or non-Draft zero-total Paid projection, otherwise manual. Reversal
  reveals the preserved choice. No manual Paid/Partial or synthetic zero
  receipt. `authorization/{commercial_details,commercial_lifecycle,field_values,
  job_planning,job_lifecycle,customer_archive_blockers}.go` and database guards
  protect edits, assignment, archive and restoration. Manual eligibility is
  distinct from effective display and from receivables.
* **Money commands:** `settlement/{bounded,office,applications,refunds,methods,
  settlement}.go` recheck current permissions and domain state on authenticated
  paths. Bounded Payment fits in full; office receipts can create Credit.
  Applications select one source, refunds consume FIFO, reversals restore exact
  sources without cascade. Keep locks, projection, activity, audit and operation
  result in the transaction. `query.go`, `customer_receipts.go`,
  `refund_history.go` and `authorization/activity_settlement.go` read history
  under separate facets. Never grant Credit from bounded authority.
* **Retirement scope:** Removing direct settlement Role authority leaves
  installed receipts, historical decoders and recovery consumers intact.
  Review editor and destination Role checks separately before removing
  legacy labels.
* **Field API and synchronization:** `api/v1/{commercial,commercial_batch,
  operation_batches,conversion,pdf,delivery,payments}.go`,
  `authorization/{commercial_operations,commercial_sync,comment_sync,file_sync}.go`.
  `readCommercial` exposes manual and effective IDs separately; sync binds
  installed and sync identity to current Job/Customer and visibility. Recheck
  scope, pricing and revision on execution. No Customer-only or Credit
  commands; reconcile uncertain operations before retry. Installed IDs and
  receipts do not authorize new intent or guarantee pre-v1 wire compatibility.
* **Conversion/history:** `conversion/{conversion,reviewed,fields}.go`,
  `settlement/unwind.go`, `authorization/conversion_legacy_receipts.go`,
  `customfields/{cycles,references}.go`. One active cycle; move current
  Comments, Files and Tags with original authors/uploaders. PDF and Delivery
  stay on original identity. Revert exact cycle only after archive restoration
  and full allocation, origin Credit and refund dependency unwind. Restore
  original Estimate as Draft with current shared values by captured key plus
  Estimate-only values; retain Invoice-only values on tombstone. Reconvert
  with new number/cycle. No current field-label inference.
* **PDF, Delivery and workers:** `handlers/{pdf_versions,selected_pdf_email,
  document_delivery}.go`, `authorization/{pdf_versions,pdf_source_history,
  pdf_source_shape,pdf_operations,delivery_operations}.go`, `delivery/{worker,
  dispatch,retry,provider}.go`, `statusflow/delivery.go`. Render reviewed
  effective workflow, allocated/applied/due and presentation. Retry exact
  snapshot/ID; conditional Sent compares unchanged eligible underlying intent
  atomically with acceptance. Lease billing worker (`113_lease_billing_worker`
  through `124_lease_manual_adjustments`) and
  `authorization/{lease_billing_worker,lease_adjustment}.go`
  must preserve generated Invoice provenance and settlement locks.
* **Lists, reports, export and audit:** `services/{invoice,search,
  dashboard_drilldown}.go`, `authorization/{collection_pages_documents,
  customer_work,discovery_sql,schedule,document_list_exports}.go` consume
  effective status. `authorization/{customer_receivables,financial_reports,
  estimate_cohorts,lease_report_billing,activity}.go`, `services/financial_*.go`,
  `exports/{financial_*,estimate_cohorts,leases,recovery}.go` and
  `handlers/activity_exports.go` keep current receivables, available Credit,
  settlement history, conversion cohorts and Lease provenance separate.
  Net Payments use entry time, unknown separately, not received date or
  migration time. Preserve protected audit and durable export bytes; recheck
  access before disclosure.
* **Backup/recovery:** `backup/{database,storage,backup,email_policy}.go`,
  `127_restore_email_policy`, `128_operation_recovery_epoch`. Preserve entire
  database plus matching files, including hidden/archived rows, snapshots,
  evidence and idempotency. Drain workers; resolve incomplete restore journal
  before migrations/access. Verify restored operation history and mail policy
  before dispatch. Restore is not permission to replay money or resend mail.

## Fixture evidence and outstanding proof

**2027-01-01 update.** The [consumer index](consumers.md#recorded-scope)
identifies the configured `3d8672b` host run. The following migration,
reconciliation and Void checks passed there. Their fixture boundaries matter:

* `cmd/freefsm/migration_installation_test.go` (repo root),
  `TestMigrationPreflightProtectsLegacyInvoicePayments`: v0.1.0 SQL
  `9b9a1e6267f581dcaf4d8e398956d88cc7e194c0`, 33 entries including the
  interior 032 gap, populated JSON receipt. Both modes reject unresolved
  Item mapping without changing JSON/ledger; corrected explicit upgrade
  checks migration success, not end-to-end financial equivalence. Recreated
  SQL fixture, not an operator backup.
* `database/{settlement,statusflow}_migration_integration_test.go`:
  through 041 tenancy, money, provenance and rollback; 043 ownership and
  pre-044 references/constraints. Isolated migration slices are not a
  production full-manifest rehearsal.
* `database/settlement_reconciliation{,_integration}_test.go`: synthetic
  fingerprint cases and a disposable archived Invoice fixture for changed
  payment fields, explicit nulls, equal-date ordering, excess Credit, rollback
  and retry. Both fingerprint tests and all five injected discrepancies in
  `TestSettlement042ReconcilesBeforeCommit` passed. The successful retry
  through 043 preserved three receipts and their allocation/Credit split.
* `database/workflow_settlement_preflight_test.go`: shared `DB.Migrate`
  boundary for startup and `-migrate`, renamed status with legacy JSON,
  normalized Payment and application-only target; repeated refusal preserves
  Invoice and ledger, corrected mapping or actual reversal permits migration.
  A Companies-first writer can finish while 042 waits; a conflicting Payment
  committed during the wait stops cutover and rolls back tenancy changes.
* `database/installed_void_preflight_test.go`: through 043 plus actual 044
  SQL with the formerly accepted contradictory mapping. Both source check
  and migration refuse active, archived and hidden conflicts without
  changing the ledger or clearing the conflict. A reversed Payment permits
  upgrade; a subsequent active effect blocks even a fully current install.
* `handlers/` populated fixtures: `bounded_payment_upgrade_test.go` (<087),
  `office_payment_upgrade_test.go` (<092), `credit_application_upgrade_test.go`
  (<093), `conversion_upgrade_test.go` (094 omitted),
  `pdf_upgrade_contract_test.go` (095 review omitted and pre-110),
  `delivery_upgrade_test.go` (<096), `commercial_archive_upgrade_test.go`
  (101/102 omitted), `financial_acceptance_upgrade_test.go` (through 124).
  These exercise different checkpoints, not interchangeable release images.
* Supporting evidence: `handlers/{commercial_server_settlement,
  commercial_settlement_integration,conversion_races,refund_conversion,
  delivery_handoff,delivery_races,bounded_payment_browser,office_payment_browser,
  credit_application_browser,pdf_browser_contract,delivery_history_browser}_test.go`;
  `handlers/{bounded_payment_backup,office_payment_backup,conversion_backup,
  pdf_backup_contract,delivery_backup,delivery_protected_backup}_test.go`.
  The five listed browser and six backup test files passed in the host run,
  including bounded Payment lost response, restored conversion receipts,
  PDF bytes and Delivery retry history with local SMTP.

**Native scope.** The earlier third qualification snapshot (manifest SHA-256
`09616beecc30d438f99254cadc772eecee4b7e4b92eaf7ea8fe08ebbb6c64a2c`,
same migration SQL) exercised populated v0.7.0 sources on Debian and FreeBSD,
explicit and startup, 55→173 entries and stable repeats. Separate foreground
cold rollback checks (receipt SHA-256 prefixes `0713d5ea7610` and
`ad3c4bf8dd37`) verified the original
Invoice, linked File and 10,000 total / 2,500 settled / 7,500 due in cents.
Those installations already had normalized settlement. The later native
signal controls interrupted **126**.

**Revised host scope.** `TestStartupInterruptedSettlementCutover` passed in
`closure-suite-002`: [startup interrupted during 044](consumers.md#settlement-maintenance-window)
left 042 and 043 durable, admission closed and normalized money authoritative.
Reviewed explicit resume and HTTP restart preserved the original receipt,
allocation, Credit, links and Paid projection. Missing historical facts stay
unknown; a missing **required** mapping blocks preflight, contraction and
release.
