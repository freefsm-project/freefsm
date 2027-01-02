# Cutover authority and consumers

2027-01-01 · `3d8672b` inventory with [revised host evidence](acceptance.md) · [#111 AC1, 5, 7–9](https://github.com/freefsm-project/freefsm/issues/111)
under [#18](https://github.com/freefsm-project/freefsm/issues/18).
Read with the [ordered batch ledger](batches.md): the first column uses
**one-based positions in that list of 173 full names**, including peers.
For example, positions 44–46 are migrations **042–044**. Positions identify
files in this candidate only. Never infer an installation's state from its
row count, highest prefix or a matching filename alone.

Each position has one primary entry below. Follow shared dependencies too:
the account, operation, history and recovery rows apply across domains.
Paths are relative to `internal/`; short Go names in the request column refer
to `handlers/` → `authorization/` unless qualified. The field column names
`api/v1/` endpoints or authorized projections used by sync. “Office” means
no corresponding field management operation. Linked domain ledgers detail
the underlying columns, templates, routes, historical readers and mappings.

## Consumer index

| Positions | Current authority after verification; retain | Browser and authenticated requests | Field API and sync | Worker, reports, exports and history |
|---|---|---|---|---|
| 1, 20, 57–58, 73 | [Account ID and reviewed Role membership](authorization.md), protected identity and compatible grants. Pending assignments confer nothing. Keep original label, forced change, availability and disabled identities. | `middleware/auth`, `users`, `authorization`, `accounts`, `directory`, `review`; offline activation before dispatch where necessary | `auth`, `policy`, `/me` label for display; current actor and scope on every read and commit | `exports/worker` rechecks requester; protected audit retains decision evidence. Legacy labels still used by unbound callers. |
| 11, 42, 50, 54, 90–91, 96, 101, 123, 127 | Purpose-bound invitation, recovery and session state; preserve uncertain completion, session inventory and security receipts. Require review or reauthentication where provenance is missing. | `auth`, `password`, `pairing`, `sessions`, `services/session`, `hostrecovery` | [Pairing](field-api.md), `sessions`, `offline_authorization`; password login 410. Lease permits staging only. | Recovery mail and revocation use current identity; `session_operations` retains outcomes. Restore invalidates sessions. |
| 2–3, 21, 33, 52–53, 62 | [Company, Customer, Contact, Location](ownership.md) and recorded Primary links. Keep CRM and coordinates. Ambiguous company, duplicate Primary or incompatible owner requires resolution. | `customers`, `customer_children`, `customer_archive`, `master_restore`, `map_provider` | `jobs`, `field_job_links`, `job_master_context`; linked context only | `customer_work`, `discovery_sql`, `exports/{customers,master_records}`, archive and Lease dependencies |
| 4, 64, 113 | [One Item ID](items.md), separate base, Pricebook and Cost grants; retain shared NULL rows and captured lines. No ownership inference or repricing. | `items`, `line_items`, `item_boundary`, `item_selection` | `items`, `job_pricing`; selection and existing captures have distinct authority | PDF and Lease billing use captured values; `exports/items` and document history retain facet boundaries |
| 22–24, 97, 107, 115 | [Asset identity and reviewed associations](ownership.md); preserve vocabulary, legacy selection and repair evidence. [Invoice selection](invoice-assets.md) remains a display/PDF dependency. | `assets`, `asset_associations`, `job_assets`, `invoice_assets` | `jobs`, `field_job_links`, `field_lease_coverage`; selection alone grants nothing | `exports/assets`, placement, coverage, archive guards, PDF and association history |
| 124, 169 | Service Entry revisions, original evidence and batch results; missing facts stay unknown. | `service_entries`, `service_entry_operations` | `service_entries`, `service_entry_sync`, `service_entry_batch` | `exports/service_entries`, Asset history and permanent Job link guards |
| 5, 13, 32, 46, 69–72 | [Reviewed Status ID, category and revision](workflows.md); retain workflow references, redirects and captured review evidence. Archive closes ordinary Job execution. | `status_settings`, `statusflow`, `job_lifecycle`, `commercial_lifecycle` | `job_execution`, `commercial`, sync status intents; check both revisions | Schedule, workload, cohort reports, `exports/{jobs,documents}`, conditional Delivery transition and activity retain category semantics |
| 6, 29, 99, 102, 106, 110 | Project dates and current Job plan, `job_contacts`, relational assignees and dispatch interval. Preserve source instants, visits, assignment JSON mirror and singular Contact selection. | `jobs`, `projects`, `job_contacts`, `job_planning`, `job_dispatch`, `schedule_projection` | `jobs`, `job_sync`, `field_job_links`; membership changes can invalidate cursors | `schedule`, `workload`, `exports/{jobs,workload}`, dispatch review and historical planning facts |
| 14, 111, 114 | [Reviewed Subtask IDs and revisions](workflows.md), current Field Notes plus review baseline. Retain checklist JSON; position cannot target a mutation. | `jobs`, `subtasks`, `subtask_review`, `job_execution`; `services/jobvisit` still depends on legacy shape | `subtasks`, `job_execution`, `job_sync`; stale IDs and unreviewed mappings cannot confer authority | Execution activity and recorded Notes history; no synthetic author or completion event |
| 15, 48, 68, 75 | Company and typed Tag links, vocabulary identity, normalized keys and retirement; retain archived references. | `tags`, `asset_types`, `vocabulary`, `parent_access` | Office changes only; authorized parent context | Discovery, conversion transfers and Lease collaboration retain links and historical labels |
| 16, 60, 129 | Original Comment author, typed current parent, thread and removal evidence. Never substitute editor. | `comments`, `comment_eligibility`, `parent_facets` | `comments`, `comment_operations`, `comment_sync` | Conversion transfers, retained Comment history, activity and audit |
| 25, 49, 63, 88, 98, 105 | Original File uploader, parent, publication state and durable bytes. Preserve unknown digest/client, receipts, removal and transfer scope. | `files`, `file_validation`, `file_receipts` | `files`, `file_transport_operations`, `file_sync`, `file_replay` | Conversion moves links; `delivery_files` and frozen attachments survive removal. Verify bytes separately. |
| 17, 67, 87, 92, 95, 100, 112, 130 | [Typed values and definition identity](workflows.md); retain global/retired definitions, options, historical pairs, revisions and terminal validation outcomes. | `custom_fields`, `field_values`, `historical_fields`, `field_reconciliation` | `custom_fields`, `job_field_sync`, `job_field_receipts`; review changed fields | `customfields/{cycles,references}`, PDF opt-in, discovery, export and hidden conversion snapshots use recorded values |
| 18, 38, 55, 108, 126 | Time subject, nullable Job, actual instants, void and GPS evidence; retain baseline and interval conflicts for review. | `time_entries`, `time_manual`, `clocks`, `time_void`, `timesheets` | `time_entries`, `clock_operations`, `clock_sync` | `time_history`, `time_exports`, `exports/timesheets`; missing GPS and old end-time provenance remain unknown |
| 10, 12, 19, 28, 30–31, 34, 37, 40, 61, 85 | Settings, zone, date format, provider URLs and readable credentials; preserve historical defaults separately from snapshots. | `settings`, `integrations`, `map_provider`, `configuration`, `database/integration_preflight` | Office changes; authorized defaults and rendered document results | PDF rendering, schedule, billing calendar, recovery mail and Delivery; never substitute present settings for recorded sender intent |
| 35, 39, 41, 66, 170 | Personal layout, font, schedule, explicit theme import and list revision/reset state. | `dashboard`, `schedule_state`, `presentation`, `list_state` | Office; no field authorization from preferences | List filters feed authorized reports/exports; reset and cookie state confer no scope |
| 7–9, 36, 43, 74, 77–78, 80, 82–83, 109, 116–117, 125 | [Commercial identity](financial.md), issued numbers, anchors, dates, terms, accepted lines, tax and revisions. Preserve legacy arithmetic decoder for empty `financial`, old operation intent and number reservations. | `estimates`, `invoices`, `document_defaults`, `numbering_review`, `commercial_details` | `commercial`, `commercial_batch`, `commercial_operations`, `commercial_sync` | PDF source, billing, `financial_reports`, `estimate_cohorts`, `exports/documents` and commercial history use recorded figures |
| 27, 145–146 | Archive timestamp and effective eligibility; conversion tombstones remain independent. | `archive_guard`, `master_restore`, `job_lifecycle`, `commercial_lifecycle` | `parent_access`, `commercial_sync`, `job_sync` remove inaccessible context | Archive guards, discovery, historical reports and export filters; Delivery checks current eligibility |
| 44, 128, 131–136 | [Immutable money and reversals](financial.md); keep projection, original receipt IDs, provenance, labels and command results. See below. | `settlement`, `office_payment`, `credit_applications`, `refunds`, `payment_methods`, `settlement/query` | `payments` bounded only; `commercial_sync` separates manual and effective status | `customer_receivables`, `financial_reports`, `activity_settlement`, `exports/financial_*`, PDF, Lease reports and unwind |
| 45, 137 | Exact cycle, snapshots, hidden source, pairing, transfers and original operation result. A link alone cannot establish conversion. | `conversion_reviewed`, `conversion/reviewed`, `settlement/unwind` | `conversion`, `conversion_legacy_receipts`, `commercial_sync` | `commercial_history`, `exports/estimate_cohorts`, retained PDFs and Delivery stay on original identity |
| 79, 84, 138, 140 | Immutable PDF version, source shape, clocks and selected version; retain earlier File and outbox copies independently. | `pdf_versions`, `selected_pdf_email`, `pdf_source_history` | `pdf`, `pdf_operations`, `pdf_field` | `delivery/worker` uses frozen bytes; stale/unknown evidence requires review, download never regenerates |
| 47, 65, 86, 139, 141–144 | Outbox snapshot, attachments, expectations, attempts, dispatch fence and retry result. Preserve unknown handoff and missing sender. | `document_delivery`, `document_email`, `email_reconciliation` | `delivery`, `delivery_operations`, commercial context | `delivery/{worker,dispatch,retry,provider}`, `statusflow/delivery`, events and mail policy; no inferred acceptance or automatic resend from migration |
| 26, 51, 59, 103–104, 120, 122 | Separate operational events, protected evidence and host audit. Indexes and projections add no historical actors. | `activity`, `audit`, `auditview`, `protectedaudit` | `activity` and filtered parent history | `exports/{activity,audit}` and `activity_exports`; preserve source event identity and unknown attribution |
| 76, 89, 93, 121, 171, 173 | Admission, execution fence, observed epoch and domain result are distinct. Keep collisions, read-only outcomes and original receipts. | `save_actions`, `saveaction`, `web_action` | `operation_batches`, `operation_admission`; reconcile original ID before retry | Worker/recovery status checks use durable outcomes; an admission alone proves no effect |
| 118–119 | Authorized membership snapshot and continuity evidence; preserve installed anchors until verified or invalidated. | `job_contacts`, `job_dispatch`, `job_planning` change scope | `sync`, `job_sync`, `job_sync_model`, `api/v1/reference`; [pending work procedure](../api-job-sync.md#contact-upgrade-and-pending-work) before any sync | Old cursors and client queues are outside server backup guarantees; no automatic replay |
| 94 | Durable export request, requester, publication and recovery state; keep output and failed attempts. | `exports`, `financial_exports`, `time_exports`, `work_exports`, `lease_exports`, `activity_exports` | Office | `exports/{worker,recovery,download}` and domain adapters above recheck authority; generation and disclosure are separate |
| 81, 147–156 | Lease number, draft selections, finalized coverage, placement intervals and dependencies. Retain terminated and archived facts. | `leases`, `lease_registration`, `lease_details`, `lease_finalization`, `lease_lifecycle` | `field_lease_coverage` indicator only | `lease_workspace`, `lease_dependencies`, `lease_report`, `exports/leases`, master guards and coverage history |
| 157–168 | Obligations, generations, replacements, attempts, dispositions, coverage, notices, corrections, revisions and adjustments each retain their own history. | `lease_coverage`, `lease_notice`, `lease_correction`, `lease_billing_revision`, `lease_adjustment` | Office; no field billing control | `lease_billing_worker`, `lease_billing_retry`, `lease_billing_history`, `lease_report_billing`, `lease_exports`; reconcile pending periods against actual issued Invoices |
| 56, 172 | Backup activity, external journal, completion marker and restore mail policy. Preserve **every row above**, all sequences and matching durable files. | `backup`, `backupactivity`, `instancecontrol` gate initiation, maintenance and status | Admission closed during destructive recovery; fresh authentication and authorized synchronization after restore | `backup/{database,storage,resolution,email_policy}`, `emailpolicy` and startup resolve generation before migration, access or claims. Prior-version rollback requires the matching cold generation. |

## Settlement maintenance window

Drain all writers, readers and workers, preserve the matching prior generation
and follow the [financial checks](financial.md#maintenance-window-and-blocking-checks).
The [runner](../../internal/database/database.go) commits each file with its
ledger entry. These are distinct restart states:

| Last durable state | Authority and recovery rule | Passing host observations at `3d8672b` |
|---|---|---|
| Before 042 or failed 042 | Inline receipts remain the source. Locked staging is transaction-local in lifetime. Reviewed mappings suppress the old monetary-label rewrite. Check tenancy, amounts, provenance, allocations and excess Credit before commit. | `TestMigrationPreflightProtectsLegacyInvoicePayments` preserved JSON and ledger on refusal in both modes. [TestSettlement042ReconcilesBeforeCommit](../../internal/database/settlement_reconciliation_integration_test.go) rejected five altered producers, retained archived input without staging, ledger entry or normalized table, then retried successfully: three receipts, 10,000 cents allocated and 2,500 cents Credit. |
| 042 committed, 043 pending | Inline column and staging gone. Only normalized records determine money. Verify checkpoint, splits and original evidence; never replay 042. Keep service closed through ownership and workflow checks. Older installed SQL may lack provenance; 090 cannot recover missing facts. | `TestSettlementMigration042Integration` covers conversion and refusal; `TestConversionMigration043BackfillsLegacyRelationOwnershipIntegration` exercises reconstructed pre-043 ownership. Neither establishes a process stop exactly after committing 042. |
| 043 committed, 044 pending | Preserve normalized money, cycle identities and temporary workflow columns. Re-inventory actual definitions and references; stop on a stale review or active effect mapped to Void. | [TestReviewedVoidSettlementPreflight](../../internal/database/workflow_settlement_preflight_test.go) twice refused each of inline, normalized Payment and application-only conflicts without changing target Invoice or ledger. Corrected mapping or reversal allowed completion with one original receipt. [TestReviewedWorkflowMigrationModes](../../cmd/freefsm/reviewed_workflow_installation_test.go) exercised reviewed cutover and restart in both modes with **zero** Payments. |
| 044 committed | Reviewed manual category governs workflow; derive Partial/Paid from live effects and the zero-total rule. Keep `settlement_state` as projection. Temporary role/convertibility columns are gone. Recheck installed Void conflicts even with no files pending. | `TestInstalledVoidSettlementPreflight` covered active, archived, hidden and reversed cases. `TestCommercialFinancialHTTPPDFSettlementAgreement`, `TestCommercialSyncInvoiceSettlementAPI` and `TestLeaseReportSettlementAuthorityHTTP` exercised downstream consumers separately. |

**Revised Linux host, 2027-01-01.**
[TestStartupInterruptedSettlementCutover](../../cmd/freefsm/settlement_interruption_linux_test.go)
passed in `closure-suite-002`. Startup from a populated pre-042 fixture was
killed with SIGKILL while the 044 ledger insert was blocked after its SQL.
The listener refused connection. During the wait and after exit, maintenance
denied admission and the four worker claim tables were absent. This fixture
cannot exercise claims against existing queues.

The ledger retained every entry through **043**. The original Status reference
survived 044 rollback. Inline payments and both staging tables were gone.
One normalized receipt retained its UUID, source JSON and unknown actor and
entry time: 12,500 cents received, 10,000 allocated, 2,500 source Credit.
Fresh workflow inventory and review allowed `-migrate` to complete all 173
entries without replaying 042. After completion and HTTP restart, the original
money rows, document links and numbering matched, the reviewed manual slot
was Sent with its evidence, and the projection remained Paid. Restart preserved
the completed ledger. Never delete a checkpoint to force replay.

The earlier `TestSignalDuringInstalledMigration` and native PG16 interruptions
in both modes stopped at **126**, retaining 125 and resuming to 173 entries.
The populated 044 interruption was witnessed on the host only.

## Recorded scope

The revised candidate passed the full configured host suite `closure-suite-002`
(manifest SHA-256 `14be30daabdbe0f46fe6a5adc69931c49b12c7deb1c43bd8f84294344f907d77`).
See [acceptance](acceptance.md) and the [settlement caller trace](financial.md#consumer-trace-and-retirement-conditions).
The checkpoint table and host cases listed below cite the earlier `3d8672b` PG18.3 run
(sanitized events SHA-256 `d8285cbaa2e6cb6243c02473c2133833434387e5bcb8faab2a7a3cec1021c6cc`).
They supersede earlier “unexecuted” notes only for those cases.

* `TestLeaseBillingPopulatedNativeUpgrade`, `TestLeaseRetainedTimelineReviewedUpgrade`,
  `TestLeaseBillingRevisionPopulatedUpgrade` and `TestLeaseAdjustmentPopulatedUpgrade`
  cover populated intermediate Lease fixtures in the host suite.
* `TestOperationalListExportInterruptedWorkerRestartReplayHTTP`,
  `TestOperationalListExportActualGrantRevocationBoundaries`,
  `TestFinancialAcceptanceIndependentExportGrantsHTTP`,
  `TestWorkReportsEarlierSchemaUpgradePreservesCohortFactsHTTP`,
  `TestBackupHistoricalDomainRoundTrip` and
  `TestUnsupportedExecutableRecoversInterruptedRestoreBeforeMigration`
  cover separate downstream paths. No native destructive recovery claim.
* Both native targets reached all 173 entries from populated 55-entry
  sources and 170-entry RC1. In the primary predecessor case each stopped
  at 109 entries, then resumed after authenticated membership and dispatch
  decisions. These sources already had 042 and 044. See [fixtures](fixtures.md)
  for inherited history and exclusions.

**Retirement boundary.** The revised settlement service retires direct Role
authority. Historical fixture operations are isolated behind a Go test guard.
Keep installed evidence, projections, compatibility readers and recovery data
while consumers depend on them. Further removal requires verified migration
and zero remaining readers and writers. Resolve required installation reviews
and reconcile pending client intent and receipts before reopening. This
inventory cannot certify unknown external clients or authorize release.
