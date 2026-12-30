# Workflow and field-work cutover — #111

**Contraction blocked.** This source and fixture inventory includes the #111
cutover changes. It is not a record of any operator's approvals.
Apply [#18](https://github.com/freefsm-project/freefsm/issues/18) JOB-01–04,
CFG-02, COL-04, TIM-01–03, OFF-01–04/08–09 and ADRs 2–3. Invoice settlement
and manual versus effective Status require the separate financial cutover.

Paths below are relative to `internal/`. Batch names abbreviate
`database/migrations/<name>.up.sql`; use full names in `schema_migrations`
(several batches share a number). Check the installed history against
`database/migration_histories.txt`, `migration_tables.sql` and `migration_source.go`.
`database/database.go` runs pending files transactionally **per file**. A later
stop does not undo earlier commits. Do not serve between batches or replay an
already recorded migration. Rehearse on a preserved copy first.

## Expand → migrate: facts, authority and stop conditions

| Source → batch | Evidence-based mapping and verification before switching readers |
|---|---|
| `005_status_workflows`, `006_jobs_projects`, `007_invoices_estimates`, `013_project_workflow`, `032_invoice_invoiced_status` → `044_category_status_workflows` | For installed definitions pending 044, stop writers and use [workflow preflight](../workflow-configuration.md). `database/workflow_preflight.go` snapshots raw workflows, definitions and all four record types' references, including archive and conversion-hidden flags, before the pending settlement rewrite. Supply `FREEFSM_WORKFLOW_MAPPING_FILE` with every **Status ID** mapped under its own object type. Missing/stale/wrong-type or derived Invoice choices block. Retain `workflow_migration_evidence`; compare IDs, references and review snapshot, not labels. `database/initialization.go` fresh seeds are not an installed-data mapping. Already-applied 044 cannot recover discarded definitions or prove old transitions. |
| Configurable labels, global ordering, `estimate_convertible`, `document_role` → category/default | Job keys `job:{new,travel_time,in_progress,pending,completed,canceled}`; Project `project:{new,in_progress,pending,completed,canceled}`; Estimate `estimate:{draft,estimate,sent,accepted,rejected,completed}`. Invoice review accepts `invoice:{draft,invoiced,sent,void}` only. 044 rejects duplicate normalized labels, seeds missing categories, ranks **within reviewed meaning** by preferred label (including Opportunity for Project New), then `sort_order,id`; rank 1 becomes default. Check those defaults explicitly. 044 drops the two behavior columns; Status does not confer conversion. Preserve null/unresolved references as unknown; require explicit repair before relying on them, never assign today's default as history. |
| `058_workflow_{evidence,reference_integrity,replacement,revisions}`, `069_delivery_workflow_intent`, `073_project_contract` | Protect evidence, restrict reference deletion, distinguish record `status_revision` from definition `meaning_revision`. Same-category replacement covers active, archived and hidden references and default atomically; frozen Delivery intent is not rewritten. A rename is cosmetic; category move or replacement requires fresh intent, even after ABA. Project `project_legacy_review` keeps raw timestamps, zone and review reasons; derive planned dates only in a known zone. Display Completed as 100; recorded 100 does not establish earlier manual progress. Resolve ownership, invalid dates/progress and unknown prior progress explicitly. |
| `014_job_subtasks` JSON index → `076_subtask_identity` | Inventory every nonempty `jobs.subtasks` in `subtask_legacy_reviews`, including archived Jobs. `authorization/subtask_review.go` also inventories late finds. A protected web Administrator acknowledges the exact current snapshot. Require a nonblank `title` and boolean `completed`. Optional integer `sort_order` defaults to zero when omitted. Explicit `null` in either `completed` or `sort_order` rejects the entire review (HTTP 400) and leaves the evidence pending. Reject unexpected IDs/keys or malformed rows. Preserve repeated titles. Map **(Job, zero-based original position)** once to a generated `job_subtasks.id` UUID and independent completion revision. Keep sort order, tie break by legacy position, recorded JSON and mapping. A completed baseline has unknown actor/time and no synthetic completion history. Reconcile each position and value, not just counts. Require explicit evidence for ambiguous rows; never reinterpret a queued index as an ID. |
| `006` Job details, `008_jobs_line_items`, `029_job_assignments` → `074_job_planning`, `075_job_title_whitespace`, `076_asset_associations`, `076_job_pricing`, `085_asset_service_entries` | Retain Job ID, `job_type` title, Customer and explicit Project/Location. Review blank titles, missing ownership and cross-Customer links. Singular `customer_contact_id` seeds `job_contacts`; singular `asset_id` seeds `job_asset_links` under separate Asset review. Historical mismatches confer no access; no Primary inference. Preserve mirror triggers and permanent `job_customer_blockers`. Validate line snapshot shape/IDs without catalog reselection, repricing or inventing source identity; unresolved lines stop. |
| Visits, assignment JSON/role labels, timestamp due → `076_job_dispatch` | `job_dispatch_legacy_inventory` retains raw Job, assignment rows and zone. Validate one ordered interval, containing arrival window, and equal assignees in `job_assignments`; retain relationship IDs. Convert due once to the company-local **date**. Unknown zone, inconsistent JSON, labels, visits or invalid interval/window need exact-source protected Administrator `job_dispatch_legacy_approvals` with offset instants, date and retained IDs ([procedure](../job-dispatch.md)). Do not choose a visit, infer primary/permission, remove disabled assignees or invent past overlap acknowledgments. `jobs.assignments` is refreshed presentation. |
| `tech_notes` → `076_job_execution` | Current bytes remain on Job. `job_notes_history` records a migration baseline, no past author/acceptance. Nonempty `job_notes_reviews` require protected acknowledgment with reason before edits. Verify independent notes, planning and Status revision guards, including `job_contacts`; retain history, reviews and `job_execution_receipts`. A baseline UUID is not evidence of an edit. |
| Parent JSON and `017_custom_field_definitions`, `043_estimate_invoice_conversion` → `058_typed_custom_fields`, `070_field_retirement` | `customfields/preflight.go` locks definitions, cycles and Customer/Project/Job/Asset/Estimate/Invoice values, including hidden and archived. Resolve orphan/wrong-parent/duplicate or invalid values, ambiguous names/options, unsupported types and unreviewed numeric precision (0–18) without coercion. Preserve definition IDs and exact option text; defaults prospective, PDF inclusion initially off, retirement retains values. Later Lease fields are not evidence of a legacy Lease mapping. |
| Current `conversion_key` vs historical pairs → `072_historical_field_review`, `073_retained_global_fields` | Retain NULL-company definitions as global. Reject shadowing and incompatible pairs. Only explicit one-to-one Estimate/Invoice keys with matching type, precision and ordered options establish new pairs. Compare cycle `field_pairs` and `field_definitions`, not today's names or keys. Missing or suspect empty captures omitting globals require independent [cycle review](../custom-field-evolution.md) in `conversion_field_reviews`, never rewriting the source. Block unsafe edits/revert until representable; restore original Estimate-only and current shared values without defaults. |
| Whole Job values → `071_field_reconciliation`, `076_job_field_terminal_receipts`, `087_job_field_validation_reason` | `job_field_revisions` baselines per definition; `job_field_operations` preserves terminal outcomes even for nonexistent targets. Independent value grant and atomic changed-value patch, no general planning authority implied. Require fresh review for conflicting revisions or newly invalid options; no automatic backfill on reactivation. |
| `018_time_entries`, `036_time_entry_job_id` → `053_active_time_entry_invariant`, `076_clock_evidence`, `085_time_entry_history` | Keep entry/subject/source, optional Job, instants, notes and original coordinate columns. Multiple active entries stop 053 pending documented repair; never close at the next start. `time_clock_gps`, leases and receipts are separate, no invented capture, accuracy, event or operation. `retained_at_upgrade` and Job title snapshot describe cutover only. Inspect `time_entry_review_required` for overlap, future or unordered facts; correct/void explicitly. Nonvoid sole-active constraint; void preserves facts, including a missing end. |

## Consumer ledger → contract gates

Browser paths below start in `templates/*.templ` and authenticated handlers in
`handlers/router.go`; field routes start in `api/v1/api.go`. For every row,
`api/v1/{sync,operation_batches}.go`, `authorization/{job_sync,job_field_sync,operation_batches}.go`
and `api/v1/reference/` are the snapshot, batch and pending-client review surface
where supported. `078_job_sync`, `079_job_sync_continuity`, `082_operation_admission`,
`084_security_operation_receipts`, `086_offline_authorization` and
`128_operation_recovery_epoch` are continuity/receipt boundaries, not permission
to replay old intent. Pre-v1 positional, untargeted or revisionless writes have
no compatibility guarantee. Re-read authorized state and submit newly reviewed
intent; reconcile unknown outcomes first.

| Representation | Browser and authenticated request | Field API and sync | Worker, report, export and history consumers |
|---|---|---|---|
| Workflow / Job lifecycle | `status_settings`, `status_control`, `jobs_show`; `handlers/{status_settings,statusflow,jobs,job_execution}.go`, `statusflow/{statusflow,intent}.go`, `authorization/{job_execution,job_lifecycle,job_planning}.go`. Creation selects New. Explicit transitions only; Completed/Canceled remain actionable. Archive (`deleted_at`) is read-only; reopening checks historical links. | `api/v1/{jobs,job_execution,commercial}.go`, Status intents + record/meaning revisions, `authorization/job_field_sync.go`; no settings write. | `delivery/worker.go`, `statusflow/` acceptance hooks consume document intent, never advance Jobs. `services/dashboard_{work,drilldown}.go`, `authorization/workload.go`, `handlers/schedule_state.go`, `exports/{jobs,workload,master_records,documents,estimate_cohorts}.go` use category for completion/overdue/cohorts, not closure. Preserve definition audit and record activity separately. |
| Checklist | `jobs_{form,show,subtasks}`, `handlers/{jobs,subtasks}.go`, `services/{job,jobvisit}.go`, `authorization/{subtask_review,subtasks}.go`. Planning preserves IDs; completion/reopen uses independent revision. | `api/v1/jobs.go` list/detail DTOs use `FieldJobTargets` → `currentChecklist` in `authorization/{field_job_links,subtasks}.go`. Only active `job_subtasks` supply entries; pending review returns an empty list and review flag. `api/v1/{jobs,subtasks}.go`: UUID PATCH, receipts, ordered sync and tombstones. `services/api_mutation.go` positional entry point denies. | No dedicated checklist report or worker found. Retain `subtask_history`, removed rows, `subtask_operation_receipts` and activity exports. `jobs.subtasks` still feeds late-import review detection and is refreshed by `projectSubtasks`; **do not drop**. |
| Planning, schedule, assignment, pricing | `jobs_form`, `job_{contacts,assets,links,dispatch}`, `schedule`; `handlers/{jobs,job_dispatch,schedule_projection}.go`, `services/job.go`, `authorization/job_{contacts,assets,links,dispatch}.go`. Both legacy occurrence POSTs deny access. | Job context, assignment visibility, schedule and separately authorized pricing via `api/v1/{jobs,job_pricing}.go`, `authorization/{job_master_context,job_sync_model}.go`; no dispatch/planning mutation. | `services/dashboard_work.go`, `authorization/{schedule,workload,job_operational_exports}.go`, `exports/{jobs,workload,master_records}.go` plus dispatch reviews and activity. Retain singular mirrors, JSON, visits and role-label inventory until form and export reads are reconciled. |
| Field Notes | `job_execution`, `handlers/job_execution.go`, `authorization/job_execution.go`; no web occurrence copy. | `api/v1/job_execution.go`, `/jobs/{id}/field-notes` and `/history`, `authorization/job_field_sync.go`; stale independent revision conflicts. | No separate notes worker/report identified. Notes history, audit, operational activity and authorized history export must distinguish baseline and attributed edits. |
| Typed/shared fields | `custom_fields_{admin,widget}`, `handlers/{custom_fields,field_values,job_field_values,historical_fields,field_conversion_preview}.go`, `services/field_transaction.go`, `customfields/{values,references,cycles}.go`, `conversion/{fields,preview,reviewed}.go`. | `api/v1/{custom_fields,commercial,conversion,pdf}.go`, `authorization/{field_reconciliation,job_custom_field_sync}.go`; Job patches distinct from whole-commercial revision. Pairing configuration/review web only. | `authorization/{discovery_sql,pdf_field,pdf_versions,lease_billing_worker}.go`: searchable active fields, selected PDF output and generated Invoice inputs. Preserve cycle snapshots, review evidence, PDFs and frozen Delivery bytes. Fixed CSV schemas in `exports/` are not a backup of arbitrary field JSON. |
| Time and GPS | `clock_widget`, `clock_location`, `time_manual`, `timesheet`; `handlers/{jobs,time_entries,time_manual,timesheets,time_exports}.go`, `authorization/{clocks,manual_time,time_void,time_history,time_entry_access}.go`. | `api/v1/{time_entries,clock_json}.go`, `authorization/{clock_operations,clock_sync,clock_gps}.go`. Exact-entry out after assignment loss/archive keeps link without context; new Job clock-in requires eligibility. No API correction, manual or void. | `authorization/{timesheets,time_exports}.go`, `exports/timesheets.go`: provisional active time, company-day splits, void exclusion, independent GPS. New event evidence is not a rewrite of legacy coordinates. Keep correction/void history and receipts. No background auto-close. |

**Shared consumers for every row.** Trace `074_operational_activity`,
`081_operational_event_contract`, `083_execution_activity` through
`authorization/activity.go`, `handlers/activity.go`, `api/v1/activity.go`,
`exports/{activity,audit,worker,download,recovery}.go`. Keep historical payloads
as recorded; reauthorize disclosure, including old Ready exports. `backup/database.go`
dumps the public schema/data including reviews, sequences, archived/hidden rows,
receipts and pending operations; `backup/{backup,storage}.go` handles durable files,
staging and recovery (`Manager.Recover`). Verify matched schema/build restore and
pre-restore rollback before reopening workers. A prior binary needs its own
matching pre-upgrade database/files and external keys, not a down migration.
After restore require fresh authentication, resync and explicit uncertain-work
review; a lost post-backup receipt proves nothing.

### Phase 2 source trace (5ac2da6 plus working edits)

At `5ac2da6`, `handlers/jobs.go` read checklist JSON for Show and Edit and
fell back to assignment JSON on an empty or failed row lookup. Both now read
`FieldJobTargets` and `JobService.Assignments`; a failed lookup stops rendering.
`SaveChecklistPlanning` compares displayed identity, title, order and completion
state/revision against `currentChecklist` in the details transaction. An unchanged
form leaves the JSON and history alone. Pending rows remain available through
protected review; the general editor receives no executable entries.

`services/job.go` previously compared submissions to `jobs.assignments` before
calling `JobPlanningFacets`, then replaced relationships even on equality.
An exact echo could therefore create or remove assignments after drift.
Details now ignores an empty list only when `job_assignments` is empty;
other assignment submissions hit the existing grant and dispatch conflict
checks. `authorization/job_dispatch.go` remains the reviewed writer. Keep
the JSON, review inventory and relationship IDs, including disabled assignees.
The retired occurrence service below still reads both projections.

New regression locators:
`TestSubtaskWebPlanningIgnoresLegacyProjectionHTTP` and
`TestJobDispatchDetailsIgnoreStaleAssignmentProjectionHTTP` in
`handlers/{subtasks,job_dispatch}_integration_test.go`.

## Evidence and unresolved work

These are fixture locators, not a claim that every test was run:

- `database/{workflow_preflight_test,statusflow_migration_integration_test,project_contract_migration_integration_test}.go`,
  `statusflow/statusflow_integration_test.go` (including hidden replacement),
  `TestWorkflowIntentProductionAPI`, `TestJobExecutionSemanticStatusAndABAAPI`.
  The #111 `TestFixedCategorySemanticsIgnoreEditableLabels` correction covers
  both the public predicate and category catalog; completion still counts.
- `handlers/{subtasks_integration_test,subtasks_acceptance_test,subtasks_browser_test,job_execution_integration_test,job_field_sync_test}.go`:
  snapshot adoption, ambiguous references, finished Jobs, replay, races,
  audit rollback, review and scope loss. `TestSubtaskLegacyUpgradeRequiresReviewedMappingHTTP`
  installs the pre-076 schema and migrates a populated Job.
  `TestSubtaskLegacyReviewDistinguishesNullFromZeroHTTP` exercises late inventory,
  atomic rejection of explicit nulls, and adoption of `false` with omitted or zero sort order.
- `database/job_{planning_migration,title_repair,dispatch_migration,pricing_upgrade}_integration_test.go`,
  `TestJobDispatchConcurrentOverlapAndReplayHTTP`, `TestJobDispatchPersistedBrowser`.
- `database/{typed_fields_migration_integration_test,job_fields_upgrade_integration_test}.go`,
  `handlers/typed_fields_review_integration_test.go`,
  `TestJobFieldsDisjointAndABAWeb`, `TestJobFieldsPersistedBrowser`.
- `database/active_time_entry_migration_integration_test.go`,
  `TestClockUpgradePreservesRecordedGPSAndGrants`, `TestClockExactEntryHTTP`,
  `TestClockAssignmentAndArchiveRacesHTTP`, `TestClockPersistedBrowser`.

**Retired request paths:** `handlers/router.go` sends both create- and
cancel-next-occurrence POSTs to `rejectLegacyOccurrence` (403). The forms no
longer expose either action (`TestLegacyOccurrenceCommandsCannotBypassDispatchHTTP`).
`services/job.go` still contains `CreateNextOccurrence`, which copies legacy
projections and Field Notes, but only service tests call it. The private
`services/api_mutation.go` helper `authorizeJobMutation` still contains Role
and closure checks with no caller found. `api/v1/endpoints_test.go` now checks
canonical authority for finished Jobs in
`TestFinishedJobStatusAndSubtasksRequireCanonicalAuthority`; it no longer
expects `job_closed`.

**Release blockers:** inventory pending `subtask_legacy_reviews`, `job_notes_reviews`,
`project_legacy_review.review_reasons`, unresolved cycle evidence and time conflicts
on each supported source. Require an evidenced path for malformed or archived
review targets without silently reviving them. Require zero legacy authority/read dependencies before
removing any projection. For each installed history compare original IDs, values,
links, nullable unknowns, reviews, immutable events and file bytes after retry,
interruption at each boundary, restart and backup rollback. Neither migration
names nor fresh-schema tests prove that matrix.
