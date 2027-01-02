# Migration batch ledger (#111)

Source reconciled at `3d8672b` (2027-01-01): **173** [up migrations](../../internal/database/migrations),
through `128_operation_recovery_epoch`. Each code span below is a complete
`schema_migrations.name` (append `.up.sql` for the file). Peers are separate
transactions. There is no 080. “Installed” means that exact checkpoint
committed on that installation, not that its mappings were reviewed, all
consumers switched, or the release matrix passed. See [source eligibility,
fixture results and open gates](fixtures.md).

The [authority and consumer index](consumers.md) assigns each name below to
its current readers, writers and retention decision, including
[settlement checkpoints and interruption evidence](consumers.md#settlement-maintenance-window).
The [revised host suite](acceptance.md) (`closure-suite-002`, 2027-01-01)
verified the populated startup interruption at the 044 ledger insert,
retention through 043 and reviewed resume to all 173 entries. Earlier native
interruptions targeted 126. The [settlement authority change](financial.md#consumer-trace-and-retirement-conditions)
retires a direct Role fallback without replaying historical migrations.
**No further contraction authorized.** A completed batch can still have live compatibility
readers, unresolved reviews or no populated witness for a particular branch.

The first 170 names through `126_list_state` are present in the RC1 tree.
An older installation may have only a subset, or different SQL under the
same names. The [runner](../../internal/database/database.go) skips recorded
names, not hashes. Inspect both source and destination; never assume a
revised historical file ran again.

[Phase 4 checks](../v1-ticket-109-evidence.md#phase-4-working-changes)
require a permanent, unfiltered ledger with a unique, nongenerated name
wide enough for every checkpoint. The runner verifies `INSERT ... RETURNING`,
flushes deferred constraints and rereads the checkpoint before committing
each step. A missing or renamed checkpoint rolls back that step. Preflight
checks the five SMTP column mappings against 012; credential checks require
unfiltered access to `company_settings`.

While `044_category_status_workflows` or `072_session_lifecycle` is pending,
production preflight requires a readable, nongenerated `schema_migrations.applied_at`
with full-precision `timestamptz NOT NULL DEFAULT now()`. PostgreSQL's
`CURRENT_TIMESTAMP`, `CURRENT_TIMESTAMP(6)` and `transaction_timestamp()` also
qualify. Application functions sharing a built-in name do not. Workflow review
compares a newly seeded Project workflow with checkpoint 013. Session review compares recorded
creation times with checkpoint 052. Once both consumers are installed, a
name-only ledger suffices; any remaining `NOT NULL applied_at` still needs a
default for pending name-only inserts. Preflight checks metadata without
executing defaults. Preserve the original ledger and investigate missing
evidence; never fill historical timestamps with the current time.

## Original representations and installed transitions

Consumer index positions **1–59**. Row starts, in order: 1, 6, 11, 16,
21, 26, 32, 37, 44, 48, 54.

| Checkpoints (in runner order) | Representation and disposition |
|---|---|
| `001_users`, `002_customers`, `003_locations`, `004_items`, `005_status_workflows` | Preserve account identities, legacy Role evidence, Customer/Contact and Location ownership, catalog rows and workflow references. Labels alone establish neither grants nor semantic categories. |
| `006_jobs_projects`, `007_invoices_estimates`, `008_jobs_line_items`, `009_shared_doc_seq`, `010_company_settings` | Preserve Job/Project and document links and snapshots. Shared document ID sequence advances from recorded IDs; not display numbering. Inline payments are 042 input only. |
| `011_password_reset_tokens`, `012_smtp_settings`, `013_project_workflow`, `014_job_subtasks`, `015_tags` | Historical reset links, transport settings, Project definitions, embedded checklist and Tag links. Do not equate old token purposes, checklist positions or labels with current authority. |
| `016_comments`, `017_custom_field_definitions`, `018_time_entries`, `019_company_timezone`, `020_user_force_password_change` | Retain recorded author, values, instants, display zone and credential state. No implied uploader, original revision or GPS evidence. |
| `021_company_id_multitenant`, `022_asset_types`, `023_asset_statuses`, `024_assets`, `025_files` | Nullable company anchors and Asset vocabulary, relationships and attachments are installed input; no multi-tenant product promise. File row identity and durable bytes must both survive. |
| `026_activity_logs`, `027_soft_delete`, `028_invoice_settings`, `029_job_assignments`, `030_company_email_defaults`, `031_pdf_line_item_descriptions` | Preserve operational history, archive timestamps, assignment links and rendering/mail defaults. Assignment Role text is not a grant. Defaults do not describe past sends. |
| `032_invoice_invoiced_status`, `032_location_geocoding`, `033_company_settings_map_urls`, `034_dashboard_layouts`, `034_invoice_numbers` | Workflow seed, geographic facts, provider preferences and layouts are separate from numbering. 034 fills absent Invoice numbers from IDs and raises the next-number floor, not a historical printable prefix. |
| `035_email_auto_cc`, `036_time_entry_job_id`, `037_user_font_size`, `038_company_date_format`, `039_user_schedule_preferences`, `040_invitation_tokens`, `041_customer_tax_exempt` | Preserve explicit copies, nullable Job link, per-user presentation and schedule choices, display format, invitation purpose and tax defaults. No synthetic Job for standalone time or repricing past documents. |
| `042_normalized_invoice_settlement`, `043_estimate_invoice_conversion`, `044_category_status_workflows`, `045_document_delivery_outbox` | Maintenance-only settlement cutover, conversion cycles and tombstones, category mappings and immutable outbox. 042 consumes inline payments and drops the column. 043's temporary document role/convertibility columns are removed by 044. Review before changes; do not reconstruct historical payments, conversion cycles or sends from current Status. |
| `046_tag_ownership`, `047_file_ownership`, `048_onboarding_completion`, `049_activity_keyset_indexes`, `050_customer_child_company_backfill`, `051_customer_company_backfill` | Guard target/company links; backfill resolvable anchors. 048 may substitute creation time for completion; see 070. Activity keyset indexing adds no events. |
| `052_mobile_sessions`, `053_active_time_entry_invariant`, `054_backup_activity`, `055_authorization_expansion`, `056_permission_catalog_prerequisites`, `057_protected_host_audit` | Session classification, single active clock, backup operation state, Role/grant expansion and prerequisites, distinct operator audit. Pending memberships are not effective assignments. No backfilled host attribution. |

## Expansion, reconciliation and enforcement

Consumer index positions **60–146**. Row starts: 60, 66, 73, 77, 84,
87, 94, 101, 107, 115, 120, 124, 128, 137, 141, 145.

| Checkpoints | Representation and disposition |
|---|---|
| `058_comment_threads`, `058_company_configuration`, `058_customer_masters`, `058_file_publication`, `058_item_facets`, `058_mail_sender_snapshot` | Retain Comment IDs/text, settings, master identities and legacy CRM data, File rows, Item captures and outbox. Missing thread/removal metadata, File digests and sender evidence stay unknown. |
| `058_presentation`, `058_typed_custom_fields`, `058_vocabulary_name_key`, `058_workflow_evidence`, `058_workflow_reference_integrity`, `058_workflow_replacement`, `058_workflow_revisions` | Explicit theme import only; field preflight, normalized definition identity and reviewed workflow evidence, dependent references, replacement and stale-write checks. |
| `059_directory_assignment_availability`, `059_document_terms`, `059_vocabulary`, `059_web_actions` | New selections require availability; old assignments survive. Legacy terms NULL; retirement preserves references. Browser commit receipts are distinct from requests. |
| `060_document_number_identity`, `061_customer_document_defaults`, `062_document_pdf_versions`, `063_estimate_valid_through`, `064_lease_number_defaults`, `065_optional_due_default`, `066_document_terms_initialization` | Reserve immutable numbers. Unresolved historical labels require review; retain old dates, terms and PDFs. New defaults and initialization are prospective. |
| `067_delivery_pdf_selection`, `068_integration_identity_master_guards`, `069_delivery_workflow_intent` | Preserve selection and identity evidence; guarded review exceptions do not unlock unrelated edits. Missing queued workflow revisions remain unknown. |
| `070_field_retirement`, `070_file_api_attribution`, `070_guarded_online_actions`, `070_invitation_decisions`, `070_recovery_purpose`, `071_field_reconciliation`, `071_online_read_only_outcomes` | Retain field values, File attribution evidence, admitted browser requests and outcomes. Distinguish admission, read-only result and committed effect. Review uncertain invitations and legacy recovery purpose. |
| `072_durable_exports`, `072_historical_field_review`, `072_session_lifecycle`, `073_asset_identity`, `073_file_publication_client`, `073_project_contract`, `073_retained_global_fields` | Durable export jobs, historical field and session inventories, reviewed Asset identity, unambiguous publication-client evidence, Project local dates and preserved global definitions. Unknown client cannot claim replay. |
| `074_device_pairing`, `074_job_planning`, `074_operational_activity`, `074_protected_audit_evidence`, `075_file_transfer_scope`, `075_job_title_whitespace` | New pairing records, explicit planning links, attributable activity and separate audit, parent-scoped transfer chunks, nonblank predicate without trimming stored titles. |
| `076_asset_associations`, `076_clock_evidence`, `076_commercial_revision`, `076_job_dispatch`, `076_job_execution`, `076_job_field_terminal_receipts`, `076_job_pricing`, `076_subtask_identity` | Reviewed associations and dispatch; revision baselines for documents and execution; preserve clock facts, field results, captured pricing and checklist identities. No inferred GPS accuracy, historical completion actor or catalog reselection. |
| `077_asset_association_repairs`, `077_commercial_anchors`, `078_commercial_operations`, `078_job_sync`, `079_job_sync_continuity` | Reasoned repairs, same-Customer commercial guards, operation records and sync metadata. Retain previous continuity evidence but require authoritative replacement for unsafe cursors. |
| `081_operational_event_contract`, `082_operation_admission`, `083_execution_activity`, `084_security_operation_receipts` | Separate event identity, deployment-bound admission and authoritative domain receipts. Preserve collisions without picking a winner. Only evidenced execution events project into activity. No historical security operations inferred. |
| `085_asset_service_entries`, `085_commercial_financial`, `085_time_entry_history`, `086_offline_authorization` | Service revisions, exact arithmetic for new intent with legacy interpretation preserved, time baseline and separate offline authority. Existing leases or clocks are not new grants. |
| `087_bounded_payment_operations`, `087_comment_eligibility`, `087_job_field_validation_reason`, `088_payment_method_labels`, `089_installed_payment_operations`, `090_retained_payment_provenance`, `091_payment_label_revisions`, `092_customer_payment_receipts`, `093_application_reversal_metadata` | Bound payments and retain recorded identities, methods and reversal facts. Eligibility and validation metadata do not grant actions or reconstruct old receipts. |
| `094_conversion_operation_admission`, `095_pdf_source_review`, `096_delivery_attachments`, `096_pdf_source_identity` | Reserve recorded conversion keys, keep original results authoritative; baseline rendering clocks, retain PDF bytes and nullable extra attachment evidence. |
| `097_delivery_dispatch_fence`, `098_delivery_commercial_intent`, `099_delivery_attempt_evidence`, `100_delivery_retry_receipts` | No historical handoff, commercial intent or provider correlation inferred. 097 can record **current** cancellation of unavailable pending work; unknown in-flight outcomes require lease recovery. Preserve retry identity. |
| `101_invoice_archive_effective_status`, `102_commercial_archive_readonly` | Draft precedence for zero-total Invoices, immutable archived commercial content including indirect writes. Archive and conversion-hidden timestamps remain distinct. |

## Lease, restore and operation checkpoints

Consumer index positions **147–173**. Row starts: 147, 154, 157, 162,
169, 171.

| Checkpoints | Representation and disposition |
|---|---|
| `103_master_lease_dependencies`, `104_lease_placement_timeline`, `105_draft_lease_registration`, `106_draft_lease_details`, `107_draft_lease_billing`, `108_lease_collaboration`, `109_draft_lease_lifecycle` | Dependency projections, placement validation, draft identity, intended Assets, billing selections, collaboration and archive lifecycle. Draft selections are not finalized coverage or issued Invoices. |
| `110_lease_finalization`, `111_lease_finalized_selection_guard`, `112_retained_lease_placement_timeline` | Finalization and selection guards; validate all retained finalized intervals including Terminated and archived history. Block incompatible placement rather than shift dates. |
| `113_lease_billing_worker`, `114_lease_billing_attempts`, `115_lease_generation_replacements`, `116_lease_billing_source_review`, `117_lease_billing_retry_receipts` | Preserve obligations, generation roots, issued Invoices and attempt outcomes. Replacement chains, source review flags and retry results are separate; a failed attempt is not a generation. |
| `118_lease_billing_dispositions`, `119_lease_pending_reconciliation`, `120_lease_coverage_events`, `121_lease_notice_history`, `122_lease_fact_corrections`, `123_lease_billing_revisions`, `124_lease_manual_adjustments` | Distinguish non-owed periods, pending reconciliation, coverage and notice events, corrections, billing revisions and explicit manual adjustments. Retained projections are not invented events. No synthetic link from ordinary Invoices. |
| `125_service_entry_batch_receipts`, `126_list_state` | Service Entry batch outcomes and independent per-user list query/revision. Reset tombstone is not a permission, audit event or saved-view grant. |
| `126_online_execution_fence`, `127_restore_email_policy`, `128_operation_recovery_epoch` | Opt-in execution token/fence; separate restore-mail policy and completion marker with startup import; admissions observe the current epoch at cutover, not a purported event-time epoch. |

## Dispatch review before startup

[Startup](../../cmd/freefsm/main.go) runs migrations
before serving `/settings/authorization`. If dispatch review stops migration,
verify the exact ledger checkpoint immediately before `076_job_dispatch`.
Keep the installation isolated with ordinary traffic and workers stopped.

1. If authorization is pending, use [authenticated offline maintenance](../authorization-preflight.md).
   Migration 055 froze legacy `admin` IDs for transitional review and left
   memberships unset. Review every account explicitly, including the reviewer
   and disabled users, then activate the reviewed memberships.
2. After activation, an active, same-company protected Administrator with no
   forced password change must authenticate for [dispatch review](../job-dispatch.md).
   Neither legacy approver nor Deployment Operator status suffices. Review
   the exact Job and assignment rows ordered by relationship ID. The approval
   and its audit commit together. The runner checks the latest maintenance
   audit for the Job against the reviewer, Role and digest binding the Job ID,
   source, plan, reviewer, review time and reason.
3. Retry migration under maintenance. [076 SQL](../../internal/database/migrations/076_job_dispatch.up.sql)
   rechecks source, reviewer eligibility and plan. Stop on stale or missing
   evidence. Never seed memberships, write raw approvals or bypass migration.

**SQL checks.** The inventory flags unknown zones for dated Jobs, invalid
intervals or arrival windows, visits and nonempty assignment labels. For
nonempty `jobs.assignments`, it flags non-arrays and checks each entry for a
matching `job_assignments` user ID, a nonempty role or unexpected keys. This
comparison runs from JSON to rows only. Approved plans must retain relational
assignees and resolvable JSON `user_id` values. The migration preserves the
source and rebuilds the display JSON from the relationships.

**Go runner.** [Dispatch preflight](../../internal/database/dispatch_preflight.go)
compares IDs in both directions before applying 076. Missing or partial
assignments, duplicate entries, conflicting `preserved_user_id` values and
recorded names that disagree with the user require review. Matching nonempty
JSON alone needs no approval. Keep `preserved_user_id` as original form
metadata. A conflict requires human review but never requires adding that
person as an assignee. Plans require unique numeric assignee IDs and absolute
RFC 3339 timestamps for instants. Never infer authority or a primary assignee
from the projection.
These checks do not rerun an already recorded `076_job_dispatch`.

## Cross-cutting consumer and review gates

Paths below are under `internal/`. Each row identifies the reads/writes that
must still be checked on a populated upgrade. A retained projection or old
fact is a consumer dependency, not evidence of safe deletion.

| Area | Current consumers, compatibility and unresolved gate |
|---|---|
| Company and masters | 042 locks company-bearing tables and resolves null anchors only for a sole or newly materialized legacy company; ambiguous ownership blocks. 043/046/047/050/051 tighten links. `authorization/customer_children.go`, `job_master_context.go`, `customer_archive_blockers.go`, navigation, discovery and exports must use actual ownership and Primary flags, not legacy CRM state. Review duplicate primaries, cross-company references and name collisions before retry. `TestCustomerMasterPreflightAndUpgradePreserveAmbiguousFacts`. |
| Planning and dispatch | `authorization/job_contacts.go`, `job_planning.go`, `job_execution.go`, schedule, workload, field context and sync need actual membership, not a singular Contact or inferred Primary. 074 copies explicit links. 076 retains original dispatch evidence and assignment IDs; JSON is a projection. Ambiguous schedules/assignments need explicit reviewed resolution, never an invented overlap acknowledgment. Project local dates and Job due dates capture configured-zone interpretation once. Preserve original instants and unknown progress. `TestJobPlanningUpgradePreservesOrStopsWithoutInventingFacts`, `TestJobDispatchUpgradeStopsAmbiguityAndPreservesSource`, `TestProjectUpgradePreservesFactsAndReportsUnknownProgress`. |
| Time | `authorization/clocks.go`, `clock_sync.go`, `time_entry_access.go`, `time_history.go`, `timesheets.go`, manual/void commands and GPS exports retain user, nullable Job, instants and recorded coordinates. Pending 053 blocks duplicate active starts; already-applied older SQL cannot recover lost end-time provenance. 085 records `retained_at_upgrade` without actor, title as known then, and flags conflicting intervals for review. `TestActiveTimeEntryMigration053PreservesAmbiguousHistory`; no inference from the next start. |
| Invitations, recovery and sessions | 070 reviews suspect 048 completion, invalidates affected old links and separates `legacy-unknown` from new recovery. `services/session.go`, `authorization/sessions.go`, login, pairing and API middleware distinguish recorded deadlines from 052 defaults. The runner inventories before pending 052; previously applied defaults may be indistinguishable. 072 preserves ambiguous timing for review and reauthentication. Do not extend sessions from invented use or treat invalidation as acceptance. |
| Settings and presentation | `database/integration_preflight.go`, `handlers/integrations.go`, settings, map lookup, PDF generation and Delivery consume stored settings or frozen snapshots according to purpose. Resolve unreadable credentials before migration; review warnings for unsupported map formats or queued mail without sender. `TestMailMapUpgradePreservesRecordedFacts`. Browser theme cookies, personal dashboard/schedule preferences and `authorization/list_state.go` are presentation only. Verify old layouts, explicit cookie import, absent values and reset after login/restart. |
| Activity, audit and export | `authorization/activity.go`, `auditview`, `protectedaudit`, reports and `exports` consume distinct streams. 074 projects evidenced `job.fields.edit`; 081/083 preserve source identity. Current Role/name keys cannot fill old event identities. Preserve original rows, avoid duplicate activity and apply current facet checks through export generation and download. Verify populated sealed and operational views independently. |
| Leases | `authorization/lease_workspace.go`, `lease_coverage.go`, `lease_billing_worker.go`, `lease_report_billing.go`, `lease_exports.go` and master archive guards use retained dependencies and current revisions. Reconcile disagreements through owning commands. [Populated intermediate tests](consumers.md#recorded-scope) cover selected schemas; verify the actual terminated, archived, non-owed and replacement chains present before reopening. |
| Browser, worker and recovery | `handlers/save_actions.go`, `saveaction`, API admission, sync, Delivery, exports and billing must distinguish pending intent from committed outcomes across interruption. `backup`, `backupactivity`, `emailpolicy` and `instancecontrol` must retain all tables, sequences and durable files including historical projections and unresolved records. Restore rotates the session epoch and gates mail; missing policy after completed import cannot authorize sending. Check stale receipts and pending client review separately from migration reruns. |

`TestOperationAdmissionInstalledReceiptsPreserved` and the [fixture
controls](fixtures.md) cover selected transitions only. The source-history
inventory records a finite Git traversal, not all possible installed branches.
An unrecognized history, unresolved mapping, unexplained comparison, surviving
legacy authority or missing required evidence blocks contraction. Verify on
the exact candidate before closing [#111](https://github.com/freefsm-project/freefsm/issues/111).
